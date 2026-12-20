#!/usr/bin/env node
// preview-ages: reads a trace dump (Dump logs, or the MCP dump tool's
// records as JSON lines) and prints, per tile that was live in it, its live
// spans, its captures by why, the node's preview writes, when another
// screen needed its preview, and the age of the preview the node held while
// the tile was live: how long since the node last wrote one, sampled each
// second of each span.
//
//   node scripts/preview-ages.mjs <dump.jsonl> [--json]
//
// A span opens at a url or shell open record and ends at its close or exit,
// or at the dump's last record. A capture is a preview capture or skip
// record (client/traceevent.Totals.Capture); a write is the node's SetTile
// ok record carrying preview (server.rpcSpan); a need is the node's
// preview need start or stop record (subscription.Book). An age with no write before
// it is open: at least the time since the dump's first record.
// Exit 0 with the report; exit 2 when the dump cannot be read.
import * as fs from 'node:fs';

const SAMPLE_MS = 1000;

// previewAges is the report for a dump's records.
export function previewAges(lines) {
  const recs = lines.filter((r) => typeof r.t === 'number').sort((a, b) => a.t - b.t);
  const first = recs.length ? recs[0].t : 0;
  const last = recs.length ? recs[recs.length - 1].t : 0;
  const tiles = new Map();
  const tile = (id, kind) => {
    if (!tiles.has(id)) tiles.set(id, { tile: id, kind: kind ?? '', spans: [], captures: [], writes: [], needs: [] });
    const t = tiles.get(id);
    if (kind && !t.kind) t.kind = kind;
    return t;
  };
  const open = new Map(); // tile|cid|pane → start
  for (const r of recs) {
    const kv = r.kv ?? {};
    if ((r.src === 'url' || r.src === 'shell') && kv.tile) {
      const key = `${kv.tile}|${r.cid ?? ''}|${kv.pane ?? ''}`;
      if (r.kind === 'open') {
        tile(kv.tile, r.src);
        open.set(key, r.t);
      } else if (r.kind === 'move' && kv.from) {
        const from = `${kv.tile}|${r.cid ?? ''}|${kv.from}`;
        if (open.has(from)) {
          open.set(key, open.get(from));
          open.delete(from);
        }
      } else if (r.kind === 'close' || r.kind === 'exit') {
        if (open.has(key)) {
          tile(kv.tile, r.src).spans.push({ from: open.get(key), to: r.t, end: `${r.kind}: ${r.msg}` });
          open.delete(key);
        }
      }
    } else if (r.src === 'preview' && r.kind === 'need' && kv.tile) {
      tile(kv.tile).needs.push({ t: r.t, state: r.msg, session: kv.session ?? '' });
    } else if (r.src === 'preview' && kv.tile) {
      tile(kv.tile).captures.push({ t: r.t, why: kv.why ?? '', posted: r.kind === 'capture', skipped: r.kind === 'skip' ? r.msg : '', ms: Number(kv.ms ?? 0), bytes: Number(kv.bytes ?? 0) });
    } else if (r.origin === 'node' && r.kind === 'rpc' && kv.preview && kv.id && r.msg === 'SetTile ok') {
      tile(kv.id).writes.push({ t: r.t, bytes: Number(kv.preview), api: kv.api ?? '' });
    }
  }
  for (const [key, from] of open) tiles.get(key.split('|')[0]).spans.push({ from, to: last, end: 'live at the dump' });

  const out = [];
  for (const t of tiles.values()) {
    if (t.spans.length === 0) continue;
    const ages = [];
    let openAge = false;
    for (const s of t.spans) {
      for (let at = s.from; at <= s.to; at += SAMPLE_MS) {
        const before = t.writes.filter((w) => w.t <= at);
        if (before.length) ages.push(at - before[before.length - 1].t);
        else {
          ages.push(at - first);
          openAge = true;
        }
      }
    }
    ages.sort((a, b) => a - b);
    const byWhy = {};
    for (const c of t.captures) {
      const k = c.posted ? c.why : `${c.why} (skipped: ${c.skipped})`;
      byWhy[k] = (byWhy[k] ?? 0) + 1;
    }
    out.push({
      tile: t.tile,
      kind: t.kind,
      spans: t.spans.length,
      liveMs: t.spans.reduce((n, s) => n + (s.to - s.from), 0),
      captures: byWhy,
      writes: t.writes.length,
      needs: t.needs.filter((n) => n.state === 'start').length,
      maxAgeMs: ages.length ? ages[ages.length - 1] : 0,
      medianAgeMs: ages.length ? ages[Math.floor(ages.length / 2)] : 0,
      // openAge is an age with no write before it in the dump: a lower bound.
      openAge,
      detail: t,
    });
  }
  return out;
}

function readDump(file) {
  return fs
    .readFileSync(file, 'utf8')
    .split('\n')
    .filter((l) => l.trim() !== '')
    .map((l) => JSON.parse(l));
}

const s = (ms) => (ms / 1000).toFixed(1) + ' s';

function main(argv) {
  const file = argv.find((a) => !a.startsWith('--'));
  let lines;
  try {
    lines = readDump(file);
  } catch (err) {
    console.error(`preview-ages: cannot read ${file}: ${err.message}`);
    process.exit(2);
  }
  const report = previewAges(lines);
  if (argv.includes('--json')) {
    console.log(JSON.stringify(report, null, 2));
    return;
  }
  if (report.length === 0) console.log('no tile was live in this dump');
  for (const r of report) {
    const caps = Object.entries(r.captures).map(([k, n]) => `${k} ×${n}`).join(', ') || 'none';
    const bound = r.openAge ? '≥' : '';
    console.log(`${r.tile} (${r.kind})  live ${s(r.liveMs)} in ${r.spans} span(s)`);
    console.log(`  captures: ${caps}; node writes: ${r.writes}; needed by another screen ${r.needs} time(s)`);
    console.log(`  preview age while live: max ${bound}${s(r.maxAgeMs)}, median ${bound}${s(r.medianAgeMs)}`);
  }
}

if (import.meta.url === `file://${process.argv[1]}`) main(process.argv.slice(2));
