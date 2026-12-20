import type { Page, TestInfo } from '@playwright/test';
import { test, expect, homePassword, loginToken } from './fixtures';
import type { GridwellDriver, PaneInfo } from './driver';
import { createText, createTile, setTextScroll } from './oracle';
import { dumpNow, type TraceLine } from './trace';
import { clientStats, LONG_TASK_FAIL_MS, longTasks } from './tracebudget';

// A big grid zooms and pans at frame rate: the paint budget a trackpad's
// bursts of wheel events and a pan drag are held to, read from the client's
// own draw records (traceevent.DrawAsks.Drawn). A burst is several wheel
// events in one task, as a trackpad sends them faster than the display
// paints. Two grids stand in for a notes directory: many long texts, and
// many doors over many tiles.

// P95_BUDGET_MS is the paint the spec allows at the 95th percentile. A frame
// is 16 ms; the gate's xvfb paints in software at about twice the cost of a
// GPU, and the text grid painted 196 ms here before its fixes and 20 to 30
// after.
const P95_BUDGET_MS = 40;
const BURSTS = 40;
const PER_BURST = 4;
const PAN_STEPS = 60;

// body is a note of many short lines, 8 to 30 KB, different per tile.
function body(i: number): string {
  const target = 8_000 + ((i * 7919) % 22_000);
  const lines: string[] = [`# note ${i}`];
  let n = 0;
  for (let k = 0; n < target; k++) {
    const ln = `- item ${i}.${k} ${'lorem ipsum dolor '.slice(0, 6 + ((i + k) % 12))}${'x'.repeat((k * 13) % 30)}`;
    lines.push(ln);
    n += ln.length + 1;
  }
  return lines.join('\n');
}

function pct(xs: number[], p: number): number {
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.min(s.length - 1, Math.floor((s.length - 1) * p))];
}

// enter makes a door on the focused grid, fills its grid with fill, sizes
// the window so a 15 by 8 block shows whole at one cell per 64 px, and
// descends into it at that zoom.
async function enter(
  gw: GridwellDriver,
  electronApp: any,
  fill: (grid: string) => Promise<void>,
  zoom: number,
): Promise<{ grid: string; f: PaneInfo; entered: number }> {
  await gw.resizeWindow(electronApp, 1200, 720);
  await gw.enterSource('home');
  const f0 = await gw.focused();
  const cx = Math.round(f0.cx);
  const cy = Math.round(f0.cy);
  const door = await createTile(gw.origin, f0.gridID, 'door', cx, cy);
  const grid = door.childGridId!;
  expect(grid, 'the door has a grid').toBeTruthy();
  await fill(grid);
  await expect.poll(async () => (await gw.getGrid(f0.gridID)).tiles?.some((t) => t.id === door.id)).toBe(true);
  await gw.waitIdle();
  const entered = Date.now();
  await gw.descendCell(cx, cy);
  expect((await gw.focused()).gridID, 'descended into the door').toBe(grid);
  // A grid's first visit fits what it holds.
  for (let i = 0; i < 60 && (await gw.focused()).zoom > zoom; i++) await gw.wheelAtFocusedCenter(60);
  for (let i = 0; i < 60 && (await gw.focused()).zoom < zoom * 0.95; i++) await gw.wheelAtFocusedCenter(-30);
  return { grid, f: await gw.focused(), entered };
}

// held is what the page's caches hold (the stats record's held rows) and
// the renderer's working set, which is what the pictures cost.
async function held(window: Page, gw: GridwellDriver, home: any, electronApp: any): Promise<Record<string, number>> {
  const token = await loginToken(gw.origin, homePassword(home));
  const d = await dumpNow(window, gw.origin, token);
  const s = clientStats(d.lines.filter((r) => r.cid === d.cid)) ?? {};
  const renderer: number = await electronApp.evaluate(({ app }: any) =>
    Math.max(...app.getAppMetrics().filter((m: any) => m.type === 'Tab').map((m: any) => m.memory.workingSetSize)));
  const n = (k: string) => Number(s[k] ?? 0);
  return {
    rasters: n('rasters_n'), rasterMB: n('rasters_bytes') / 2 ** 20, previews: n('previews_n'), previewMB: n('previews_bytes') / 2 ** 20,
    rows: n('rows_n'), bodies: n('bodies_n'), bodyMB: n('bodies_bytes') / 2 ** 20,
    rendererMB: renderer / 1024,
  };
}

// measure runs the wheel bursts in and out at the pane center and a pan
// drag, and reads back the draws they asked for.
function tally(rs: TraceLine[]): Record<string, number> {
  const out: Record<string, number> = {};
  for (const r of rs) {
    const k = `${r.msg}${r.kv?.now ? ' (now)' : ''}`;
    out[k] = (out[k] ?? 0) + 1;
  }
  return out;
}

async function measure(window: Page, gw: GridwellDriver, home: any, electronApp: any, f: PaneInfo, testInfo: TestInfo,
  extra: Record<string, unknown> = {}) {
  const token = await loginToken(gw.origin, homePassword(home));
  const before = await dumpNow(window, gw.origin, token);
  const mark = Math.max(0, ...before.lines.map((r) => r.seq ?? 0));
  const wheels = async (dy: number, n: number) => {
    for (let b = 0; b < n; b++) {
      await window.evaluate(
        ([x, y, d, k]) => {
          const c = document.querySelector('canvas')!;
          for (let e = 0; e < k; e++) {
            c.dispatchEvent(new WheelEvent('wheel', { clientX: x, clientY: y, deltaY: d, bubbles: true, cancelable: true }));
          }
        },
        [f.x + f.w / 2, f.y + f.h / 2, dy, PER_BURST] as [number, number, number, number],
      );
      await window.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    }
  };
  const wheelStart = Date.now();
  await wheels(-8, BURSTS / 2);
  await wheels(8, BURSTS / 2);
  const wheelEnd = Date.now();
  await gw.waitIdle();

  // A pan drag from the empty column left of the block.
  const m = window.mouse;
  const px = f.x + 16;
  const py = f.y + f.h / 2;
  await m.move(px, py);
  await m.down();
  await m.move(px + 300, py + 40, { steps: PAN_STEPS });
  await m.up();
  await gw.waitIdle();
  const panEnd = Date.now();

  const after = await dumpNow(window, gw.origin, token);
  const mine = (r: TraceLine) => r.origin === 'client' && r.cid === after.cid && (r.seq ?? 0) > mark;
  const draws = after.lines.filter((r) => mine(r) && r.src === 'render' && r.kind === 'draw');
  const inWheel = draws.filter((r) => (r.ct ?? 0) >= wheelStart && (r.ct ?? 0) <= wheelEnd);
  const inPan = draws.filter((r) => (r.ct ?? 0) > wheelEnd && (r.ct ?? 0) <= panEnd);
  const ms = draws.map((r) => Number(r.kv?.ms ?? 0));
  const report = {
    ...extra,
    draws: draws.length,
    p50: pct(ms, 0.5),
    p95: pct(ms, 0.95),
    max: Math.max(...ms),
    wheelEvents: BURSTS * PER_BURST,
    wheelPaints: inWheel.length,
    paintsPerWheelEvent: inWheel.length / (BURSTS * PER_BURST),
    panPaints: inPan.length,
    // How many of each gesture's paints came from each reason, and how many
    // were made at once rather than on a frame (traceevent.DrawNow).
    wheelWhy: tally(inWheel),
    panWhy: tally(inPan),
    // The whole page's, boot included: reported, not held, but for a page
    // frozen a second.
    longTasks: longTasks(after.lines.filter((r) => r.origin !== 'client' || r.cid === after.cid)),
    stats: clientStats(after.lines.filter((r) => r.cid === after.cid)),
    held: await held(window, gw, home, electronApp),
  };
  console.log(`perf-many-texts ${testInfo.title.slice(0, 12)} ${JSON.stringify(report)}`);
  await testInfo.attach('perf', { body: JSON.stringify(report, null, 2), contentType: 'application/json' });
  // The pan's moves paint at most once each, and a release where the pointer
  // already is moves nothing; the release's own paint (DropPanEnd's, which
  // hands the pane back its surfaces) is a drop landed, counted apart.
  const movePaints = report.panWhy['pointer move'] ?? 0;
  expect(movePaints, 'a release where the pointer already is paints nothing').toBeLessThanOrEqual(PAN_STEPS);
  expect(report.panPaints - movePaints, `the pan paints only its moves and its drop: ${JSON.stringify(report.panWhy)}`)
    .toBeLessThanOrEqual(1);
  expect(report.longTasks.maxMs, `no task blocks the page ${LONG_TASK_FAIL_MS} ms`).toBeLessThan(LONG_TASK_FAIL_MS);
  expect(report.p95, `p95 paint ms over budget: ${JSON.stringify(report)}`).toBeLessThanOrEqual(P95_BUDGET_MS);
  return before.lines;
}

test('a grid of many long texts zooms and pans within the paint budget @timing', async ({ gw, home, window, electronApp }, testInfo) => {
  test.setTimeout(240_000);
  const ids = new Set<string>();
  const { f, entered } = await enter(gw, electronApp, async (grid) => {
    for (let j = 0; j < 8; j++) {
      for (let i = 0; i < 15; i++) ids.add((await createText(gw.origin, grid, i - 7, j - 4, body(j * 15 + i))).id);
    }
  }, 1);
  // Every body painted: the paint under test is the steady one, not the load.
  await expect
    .poll(
      async () => {
        const painted: Record<string, string> = await window.evaluate(() => (window as any).__gridwellTest.paintedText());
        return [...ids].filter((id) => (painted[id] ?? '').length > 0).length;
      },
      { timeout: 60_000 },
    )
    .toBe(ids.size);
  await gw.waitIdle();
  const token = await loginToken(gw.origin, homePassword(home));
  const lines = (await dumpNow(window, gw.origin, token)).lines.filter((r) => r.origin === 'client' && (r.ct ?? 0) >= entered);
  // A body lands from a list read (traceevent.BodyRead) or a single one,
  // whose rpc record names it.
  const landed = new Map<string, number>();
  for (const r of lines) {
    const id = r.kv?.id ?? '';
    if (!ids.has(id) || landed.has(id)) continue;
    if ((r.src === 'content' && r.msg === 'body ok') || (r.src === 'rpc' && r.msg === 'ReadContent ok')) landed.set(id, r.ct ?? 0);
  }
  const lastBody = Math.max(...landed.values());
  // The reads the first paint's bodies took: one per paint that shows tiles
  // not yet read (the descent's frames, the wheel to the zoom), however many
  // bodies each shows, never one per body.
  const reads = lines.filter((r) => r.src === 'rpc' && /^ReadContent (ok|dead|error)/.test(r.msg) && (r.ct ?? 0) <= lastBody);
  const report = {
    tiles: ids.size,
    bodies: landed.size,
    reads: reads.length,
    readSizes: reads.map((r) => Number(r.kv?.n ?? 1)),
    readMs: reads.map((r) => Number(r.kv?.ms ?? 0)),
    firstBodiesMs: lastBody - entered,
  };
  expect(report.reads, `the first paint's bodies ride one read a paint: ${JSON.stringify(report)}`).toBeLessThanOrEqual(10);
  expect(report.bodies, 'every body landed').toBe(ids.size);
  await measure(window, gw, home, electronApp, f, testInfo, report);
});

test('a grid of many doors over many tiles zooms and pans within the paint budget @timing', async ({ gw, home, window, electronApp }, testInfo) => {
  test.setTimeout(300_000);
  let children = 0;
  const { f } = await enter(gw, electronApp, async (grid) => {
    // 24 doors, as a notes directory's subdirectories, each over 150 tiles,
    // on odd cells, so the wheel at the pane center is over the grid.
    for (let d = 0; d < 24; d++) {
      const door = await createTile(gw.origin, grid, 'door', 2 * (d % 6) - 5, 2 * Math.floor(d / 6) - 3);
      await Promise.all(
        Array.from({ length: 150 }, (_, k) => createTile(gw.origin, door.childGridId!, 'text', k % 15, Math.floor(k / 15))),
      );
      children += 150;
    }
  }, 0.25);
  await gw.waitIdle();
  await measure(window, gw, home, electronApp, f, testInfo, { doors: 24, children });
});

// codeNote is a note left rendered holding a fenced Go block of 2 to 6 KB,
// different per tile, coloured when its fence names the language.
function codeNote(i: number, lang: string): string {
  const lines = [`# code ${i}`, '', '```' + lang];
  for (let k = 0; k < 40 + ((i * 31) % 120); k++) {
    lines.push(`func f${i}_${k}(n int) string { return "s${k}" + fmt.Sprint(n*${k}) } // note ${k}`);
  }
  lines.push('```');
  return lines.join('\n');
}

// A grid of notes left rendered previews each as a raster of its document,
// coloured code or not (Joe, 2026-12-07: "I would like syntax highlighting
// with color on rendered files").
for (const [lang, how] of [['go', 'coloured'], ['', 'uncoloured']]) {
  test(`a grid of rendered texts with ${how} code zooms and pans within the paint budget @timing`, async ({ gw, home, window, electronApp }, testInfo) => {
    test.setTimeout(240_000);
    const ids = new Set<string>();
    const { f } = await enter(gw, electronApp, async (grid) => {
      for (let j = 0; j < 8; j++) {
        for (let i = 0; i < 15; i++) {
          const t = await createText(gw.origin, grid, i - 7, j - 4, codeNote(j * 15 + i, lang));
          await setTextScroll(gw.origin, t.id, { x: 0, y: 0, w: 0, h: 0, mode: 'rendered' });
          ids.add(t.id);
        }
      }
    }, 1);
    // Every preview is its raster, coloured or not, before the paint under test.
    await expect
      .poll(
        async () => {
          const painted: Record<string, string> = await window.evaluate(() => (window as any).__gridwellTest.paintedText());
          return [...ids].filter((id) => (painted[id] ?? '').startsWith('raster:') && painted[id].includes('class="hljs-keyword"') === (lang !== '')).length;
        },
        { timeout: 90_000 },
      )
      .toBe(ids.size);
    await gw.waitIdle();
    await measure(window, gw, home, electronApp, f, testInfo, { notes: ids.size, how });
  });
}

// A picture is held only while its tile is on screen, plus the allowance
// (Joe, 2026-12-18, of a page that kept every picture it ever drew: "this is
// ridiculous. why wouldn't we just cache the *contents* and render on
// demand?"): a pan across 400 rendered notes and back holds the pictures of
// the tiles on screen, each svgImageHeld's 2 MiB and its bitmap, and at most
// rasterprev.Allowance of others, all the way; the start shows its
// pictures again; and the pan paints within the budget, which it does into
// tiles it has not drawn because one paint makes at most rasterBuildMs of
// pictures (80 ms p95 when every new tile was made in the paint that met it).
const ALLOWANCE_MB = 128;
const PICTURE_MB = 2.5;
test('a pan across many rendered notes holds only the pictures on screen @timing', async ({ gw, home, window, electronApp }, testInfo) => {
  test.setTimeout(300_000);
  const COLS = 50;
  const at = new Map<string, [number, number]>();
  const { f } = await enter(gw, electronApp, async (grid) => {
    // Row 0 is left empty, for the pan's press.
    for (let j = 0; j < 8; j++) {
      await Promise.all(Array.from({ length: COLS }, async (_, i) => {
        const y = j < 4 ? j - 4 : j - 3;
        const t = await createText(gw.origin, grid, i - 7, y, codeNote(j * COLS + i, 'go'));
        await setTextScroll(gw.origin, t.id, { x: 0, y: 0, w: 0, h: 0, mode: 'rendered' });
        at.set(t.id, [i - 7, y]);
      }));
    }
  }, 1);
  // The tiles whose cell meets the pane now.
  const onScreen = async (): Promise<string[]> => {
    const p = await gw.focused();
    const [a, b] = [await gw.cellCenter(p.id, Math.round(p.cx), 0), await gw.cellCenter(p.id, Math.round(p.cx) + 1, 0)];
    const half = (b.x - a.x) / 2;
    const out: string[] = [];
    for (const [id, [x, y]] of at) {
      const c = await window.evaluate(([pid, cx, cy]) => (window as any).__gridwellTest.cellCenter(pid, cx, cy), [p.id, x, y] as [string, number, number]);
      if (c.x + half > p.x && c.x - half < p.x + p.w && c.y + half > p.y && c.y - half < p.y + p.h) out.push(id);
    }
    return out;
  };
  const rastersShown = async (ids: string[]): Promise<number> => {
    const tp: Record<string, { kind: string }> = await window.evaluate(() => (window as any).__gridwellTest.textPreviews());
    return ids.filter((id) => tp[id]?.kind === 'raster').length;
  };
  const start = await onScreen();
  await expect.poll(() => rastersShown(start), { timeout: 90_000 }).toBe(start.length);
  await gw.waitIdle();

  const token = await loginToken(gw.origin, homePassword(home));
  const mark = Math.max(0, ...(await dumpNow(window, gw.origin, token)).lines.map((r) => r.seq ?? 0));
  const row = (await gw.cellCenter(f.id, Math.round(f.cx), 0)).y;
  const steps: Record<string, number>[] = [];
  // The row is three pane widths from the start: two to its end, two back.
  for (const dir of [-1, -1, 1, 1]) {
    const x0 = dir > 0 ? f.x + 40 : f.x + f.w - 40;
    await window.mouse.move(x0, row);
    await window.mouse.down();
    await window.mouse.move(x0 + dir * (f.w - 80), row, { steps: 20 });
    await window.mouse.up();
    await gw.waitIdle();
    const shown = await onScreen();
    await expect.poll(() => rastersShown(shown), { timeout: 60_000, message: 'the tiles on screen show their pictures' }).toBe(shown.length);
    await gw.waitIdle();
    const h = await held(window, gw, home, electronApp);
    steps.push({ onScreen: shown.length, ...h });
    expect(h.rasterMB, `bytes held past the tiles on screen and the allowance: ${JSON.stringify(steps)}`)
      .toBeLessThanOrEqual(shown.length * PICTURE_MB + ALLOWANCE_MB);
  }
  expect(new Set(await onScreen()), 'the pan came back to the start').toEqual(new Set(start));
  expect(await rastersShown(start), 'the start shows its pictures again').toBe(start.length);

  const after = await dumpNow(window, gw.origin, token);
  const ms = after.lines.filter((r) => r.origin === 'client' && r.cid === after.cid && (r.seq ?? 0) > mark && r.src === 'render' && r.kind === 'draw')
    .map((r) => Number(r.kv?.ms ?? 0));
  const report = { tiles: at.size, draws: ms.length, p95: pct(ms, 0.95), max: Math.max(...ms),
    longTasks: longTasks(after.lines.filter((r) => r.cid === after.cid && (r.seq ?? 0) > mark)), steps };
  console.log(`perf-many-texts pan ${JSON.stringify(report)}`);
  await testInfo.attach('perf', { body: JSON.stringify(report, null, 2), contentType: 'application/json' });
  expect(report.longTasks.maxMs, `no task blocks the page ${LONG_TASK_FAIL_MS} ms`).toBeLessThan(LONG_TASK_FAIL_MS);
  expect(report.p95, `p95 paint ms over budget: ${JSON.stringify(report)}`).toBeLessThanOrEqual(P95_BUDGET_MS);
});
