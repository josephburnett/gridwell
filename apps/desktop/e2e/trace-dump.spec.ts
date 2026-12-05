import { Page } from '@playwright/test';
import { test, expect } from './fixtures';
import * as path from 'node:path';
import { pickFromNativeMenu } from './choicemenu';
import { readDump, joinedRequests, bootOrigins, describe as describeDump } from './trace';

// The trace has two halves and only a dump puts them together: the node's own
// ring, and the records the wasm client posts through /trace. This spec runs
// the gesture a user has — right-click the bar circle, pick Dump logs — and
// reads the file off disk, because the join between the halves is kv.req and
// nothing else in the suite can see it.

// The dump's path arrives as a notice, which is also how the user finds it.
async function dumpNotice(window: Page): Promise<{ severity: string; message: string }> {
  return expect
    .poll(
      async () => {
        const e = await window.evaluate(() => (window as any).__gridwellTest.errors());
        return e.notices.find((n: any) => n.source === 'trace') ?? null;
      },
      { timeout: 20_000 },
    )
    .not.toBeNull()
    .then(async () =>
      window.evaluate(
        () =>
          (window as any).__gridwellTest
            .errors()
            .notices.find((n: any) => n.source === 'trace'),
      ),
    );
}

test('Dump logs writes one file holding both halves of the trace', async ({
  electronApp,
  gw,
  home,
  window,
}) => {
  await gw.enterSource('home');
  // A gesture with server work behind it, so the join is on a call this spec
  // made rather than only on the boot's.
  const f = await gw.focused();
  await gw.openMenu();
  await gw.dragCreate('markdown', Math.round(f.cx), Math.round(f.cy));
  await gw.waitIdle();

  const cid: string = (await window.evaluate(() => (window as any).__gridwellTest.trace())).cid;
  expect(cid, 'the client mints a cid at boot').toBeTruthy();

  const popped = pickFromNativeMenu(electronApp, 'Dump logs');
  await gw.rightClickCircle();
  await popped;

  const notice = await dumpNotice(window);
  expect(notice.severity, 'a dump that worked is not an error').toBe('info');
  const named = /logs dumped to (\S+)/.exec(notice.message);
  expect(named, `the notice names the file: ${notice.message}`).toBeTruthy();
  const file = named![1];
  expect(file.startsWith(path.join(home, 'dumps')), `${file} is under this run's home`).toBe(true);

  const lines = readDump(file);
  const mine = lines.filter((r) => r.origin === 'client' && r.cid === cid);
  expect(mine.length, `no record carries this client's cid; ${describeDump(lines)}`).toBeGreaterThan(0);

  // The gesture is in the file, not only the plumbing: the press, the draw
  // the release asked for, and the verdict it took.
  const kinds = new Set(mine.map((r) => `${r.src}/${r.kind}`));
  for (const want of ['gesture/press', 'render/draw', 'gesture/release', 'drag/drop']) {
    expect([...kinds], `the dump holds a ${want} record`).toContain(want);
  }

  // A paint has a reason, and the reason has to be something that happened.
  // The notice row changes only when a notice goes up or comes down, so the
  // frames asked for under it cannot outnumber the notices in the same dump: a
  // read or write that simply worked, resolving a source that had no notice,
  // is not a reason to repaint.
  const noticeDraws = mine.filter(
    (r) => r.src === 'render' && r.kind === 'draw' && r.msg === 'notice row',
  );
  const notices = mine.filter((r) => r.kind === 'notice');
  expect(
    noticeDraws.length,
    `${noticeDraws.length} frames asked for by the notice row, against ${notices.length} notices`,
  ).toBeLessThanOrEqual(notices.length);

  // The pane is the shim's to supply, and it is what joins the release to the
  // draws and writes around it.
  // A draw is one record, and it says how long the draw took.
  const draw = mine.find((r) => r.src === 'render' && r.kind === 'draw');
  expect(Number(draw?.kv?.ms), `the draw record carries its duration: ${JSON.stringify(draw)}`)
    .toBeGreaterThanOrEqual(0);
  expect(mine.some((r) => r.src === 'render' && r.kind === 'schedule'), 'no draw is recorded twice')
    .toBe(false);

  // The dump's hand-over carries what the page holds and has done since boot.
  const stats = mine.find((r) => r.src === 'client' && r.kind === 'stats' && r.kv?.at === 'dump');
  for (const k of ['wasm_bytes', 'heap_alloc', 'paints', 'calls', 'grids_n']) {
    expect(Number(stats?.kv?.[k]), `the stats record counts ${k}: ${JSON.stringify(stats)}`).toBeGreaterThan(0);
  }
  console.log(`trace-dump stats ${JSON.stringify(stats?.kv)}`);

  // The boot record says how the page started, and the first paint when.
  const boot = mine.find((r) => r.kind === 'boot');
  const first = mine.find((r) => r.src === 'render' && r.kv?.first_ms);
  console.log(`trace-dump startup ${JSON.stringify({ ...boot?.kv, ua: undefined, first_ms: first?.kv?.first_ms })}`);
  expect(Number(boot?.kv?.fetched_bytes), `the boot record counts the module's bytes: ${JSON.stringify(boot)}`).toBeGreaterThan(0);
  expect(Number(first?.kv?.first_ms), 'the first paint ends after Go began').toBeGreaterThanOrEqual(Number(boot?.kv?.go_ms));

  const drop = mine.find((r) => r.src === 'drag' && r.kind === 'drop');
  expect(drop?.kv?.pane, `the drop record names the pane it was made in: ${JSON.stringify(drop)}`)
    .toBeTruthy();

  // The dump asks every half for what it still holds, so main's record of the
  // very pick that asked for it is in the file, not still waiting out main's
  // flush window.
  expect(
    lines.some((r) => r.origin === 'electron' && r.src === 'contextmenu' && r.kind === 'choose' && r.msg === 'dump'),
    `main's record of the Dump logs pick is in the dump; ${describeDump(lines)}`,
  ).toBe(true);
  // And main's hand-over says its processes, the page's among them, its views
  // and the IPC it answered.
  const main = lines.filter((r) => r.origin === 'electron' && r.src === 'main' && r.kind !== 'log' && r.kind !== 'renderer-log');
  console.log(`trace-dump main ${JSON.stringify(main.map((r) => [r.kind, r.msg, r.kv]))}`);
  const root = main.find((r) => r.kind === 'process' && r.kv?.panes === 'root');
  expect(Number(root?.kv?.mem_kb), `the page's process says its working set; ${JSON.stringify(main)}`).toBeGreaterThan(0);
  expect(main.some((r) => r.kind === 'views'), 'main says its views').toBe(true);
  expect(Number(main.find((r) => r.kind === 'ipc' && r.msg === 'gw:choiceMenu')?.kv?.count), 'main counts the menu it answered')
    .toBeGreaterThan(0);

  // Every origin names its build once, at its start.
  expect(bootOrigins(lines), `boot records; ${describeDump(lines)}`).toEqual(['client', 'electron', 'node']);
  expect(mine.filter((r) => r.kind === 'boot').length, 'this client boots once').toBe(1);

  const joined = joinedRequests(lines);
  expect(
    joined.length,
    `no request id names both a client and a node rpc record; ${describeDump(lines)}`,
  ).toBeGreaterThan(0);

  // Seq is the node's stamp and the one total order a reader follows. The
  // node's stats record and its server.yaml, as config records, end the file;
  // they are not the ring's and carry no seq.
  const ring = lines.filter((r) => r.seq !== undefined);
  const seqs = ring.map((r) => r.seq ?? 0);
  expect(seqs, "the dump is written in the node's own order").toEqual(
    [...seqs].sort((a, b) => a - b),
  );
  expect(
    lines.slice(ring.length).map((r) => r.src),
    'the node stats and config records come after every record of the ring',
  ).toEqual(['node', ...Array(lines.length - ring.length - 1).fill('config')]);
  const node = lines[ring.length];
  console.log(`[trace-dump] node stats ${JSON.stringify(node.kv)}`);
  expect(Number(node.kv?.db_bytes), 'the node stats record sizes gridwell.db').toBeGreaterThan(0);
});
