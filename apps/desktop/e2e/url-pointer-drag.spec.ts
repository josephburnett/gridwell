import type { ElectronApplication, Page } from '@playwright/test';
import { test, expect } from './fixtures';
import type { GridwellDriver } from './driver';
import { XPointer } from './xpointer';

// A pane gesture over a live url view draws its preview at the pointer on
// every move, on the screen the user sees (Joe, 2026-12-04: "the line should
// move with my mouse"). The pointer is the X server's own (xpointer.py), so
// the press and the moves reach the native view as a mouse's do, and the
// oracle is the screen itself: at the preview's line the screen shows what
// the canvas painted, which it cannot while the view still covers the pane.
// The view's capturePage answers late, as it does on a slow GPU, since a park
// that waits on its frame leaves the view over the preview for as long.

type Pt = { x: number; y: number };

const CAPTURE_DELAY_MS = 1200;
// One step's allowance for the draw and the compositor to reach the screen.
const SHOWN_MS = 150;

async function openLiveURL(app: ElectronApplication, gw: GridwellDriver, window: Page, marker: string): Promise<void> {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', `${gw.origin}/wasm_exec.js?${marker}=1`);
  await window.locator('#gw-url-form').evaluate((fm: HTMLFormElement) => fm.requestSubmit());
  await expect
    .poll(() => app.evaluate(({ webContents }, m) => webContents.getAllWebContents().some((w) => w.getURL().includes(m)), marker), {
      timeout: 15_000,
    })
    .toBe(true);
  await app.evaluate(
    async ({ webContents }, a) => {
      const wc: any = webContents.getAllWebContents().find((w: any) => w.getURL().includes(a.marker));
      if (wc.isLoadingMainFrame()) await new Promise<void>((res) => wc.once('did-stop-loading', () => res()));
      const capture = wc.capturePage.bind(wc);
      wc.capturePage = (...args: unknown[]) => new Promise((r) => setTimeout(() => r(capture(...args)), a.delay));
    },
    { marker, delay: CAPTURE_DELAY_MS },
  );
}

function canvasPixels(window: Page, x: number, ys: number[]): Promise<number[][]> {
  return window.evaluate(
    ([px, pys]) => {
      const canvas = document.querySelector('canvas')!;
      const s = canvas.width / canvas.getBoundingClientRect().width;
      const g = canvas.getContext('2d')!;
      return pys.map((py) => {
        const d = g.getImageData(Math.round(px * s), Math.round(py * s), 1, 1).data;
        return [d[0], d[1], d[2]];
      });
    },
    [x, ys] as [number, number[]],
  );
}

// The points of column x at ys where the screen does not show the canvas, or
// a word that the canvas painted no line there, which the column beside it
// would then match.
async function hidden(xp: XPointer, window: Page, x: number, ys: number[]): Promise<string[]> {
  const want = await canvasPixels(window, x, ys);
  const beside = await canvasPixels(window, x + 6, ys);
  if (want.every((c, i) => c.join() === beside[i].join())) return [`no line painted at x ${x}`];
  const out: string[] = [];
  for (let i = 0; i < ys.length; i++) {
    const got = await xp.pixel(x, ys[i]);
    if (got.join() !== want[i].join()) out.push(`(${x},${ys[i]}) screen ${got} canvas ${want[i]}`);
  }
  return out;
}

// drag presses button at from, waits until ready says the press has landed,
// and moves to to in steps, asserting at each that the page's drag point is
// the pointer's and the screen shows the preview in column(point).
async function drag(
  xp: XPointer,
  window: Page,
  button: number,
  from: Pt,
  to: Pt,
  point: () => Promise<Pt | null>,
  column: (at: Pt) => number,
  ys: number[],
  ready: () => Promise<boolean> = async () => true,
): Promise<void> {
  await xp.move(from.x, from.y + 30);
  await xp.move(from.x, from.y);
  await xp.down(button);
  await expect.poll(ready, { message: 'the press landed' }).toBe(true);
  const steps = 8;
  for (let i = 1; i <= steps; i++) {
    const at = { x: Math.round(from.x + ((to.x - from.x) * i) / steps), y: Math.round(from.y + ((to.y - from.y) * i) / steps) };
    await xp.move(at.x, at.y);
    await expect.poll(point, { message: `step ${i}: the page's drag point is the pointer`, timeout: SHOWN_MS, intervals: [10] }).toEqual(at);
    await expect
      .poll(() => hidden(xp, window, column(at), ys), {
        message: `step ${i}: the screen shows the preview at the pointer, ${CAPTURE_DELAY_MS} ms capture`,
        timeout: SHOWN_MS,
        intervals: [10],
      })
      .toEqual([]);
  }
  await xp.up(button);
}

for (const where of ['edge', 'view'] as const) {
  test(`a right-drag split pressed on a live url pane's ${where} draws its line at the pointer on every move @timing`, async ({
    electronApp,
    gw,
    window,
  }) => {
    await openLiveURL(electronApp, gw, window, `gwe2epointersplit${where}`);
    const p = await gw.focused();
    const y = Math.round(p.y + p.h / 2);
    // The edge is the pane's border, outside the view's inset; inside is the
    // view's left third, outside the swap third.
    const from = { x: Math.round(where === 'edge' ? p.x + 2 : p.x + p.w * 0.15), y };
    const to = { x: Math.round(p.x + p.w * 0.6), y };
    const ys = [0.25, 0.3, 0.7, 0.75].map((f) => Math.round(p.y + p.h * f));
    const dragAt = () =>
      window.evaluate(() => {
        const rd = (window as any).__gridwellTest.rightDrag();
        return rd && { x: rd.x, y: rd.y };
      });
    const xp = await XPointer.open(electronApp);
    try {
      await drag(xp, window, 3, from, to, dragAt, (at) => at.x, ys);
    } finally {
      xp.close();
    }
    await gw.waitIdle();
    expect((await gw.panes()).length, 'the release split the pane').toBe(2);
  });
}

test('a left-drag of the divider beside a live url view draws the boundary at the pointer on every move @timing', async ({
  electronApp,
  gw,
  window,
}) => {
  await openLiveURL(electronApp, gw, window, 'gwe2epointerdivider');
  const urlPaneId = (await gw.focused()).id;
  await gw.splitFocusedPaneVertical();
  await gw.waitIdle();
  const [left] = (await gw.panes()).slice().sort((a, b) => a.x - b.x);
  expect(left.id, 'the live url pane is the left one').toBe(urlPaneId);
  await expect
    .poll(() => electronApp.evaluate((_e, id) => (globalThis as any).__gwRegistry.viewBoundsFor(id)?.x, urlPaneId))
    .toBeGreaterThanOrEqual(0);
  const y = Math.round(left.y + left.h / 2);
  // In the grab band, on the view: 8 px inside the divider, past the inset.
  const gx = Math.round(left.x + left.w);
  const from = { x: gx - 8, y };
  const to = { x: gx - 248, y };
  const divider = async (): Promise<Pt | null> => {
    const ps = (await gw.panes()).filter((q) => q.id === urlPaneId);
    const armed = await window.evaluate(() => (window as any).__gridwellTest.idleDetail().leftResize);
    return armed && ps.length ? { x: Math.round(ps[0].x + ps[0].w), y } : null;
  };
  // Dashes of 4: eight rows hold at least one painted pixel of the line.
  const ys = Array.from({ length: 8 }, (_, i) => Math.round(left.y + left.h * 0.3) + i);
  const xp = await XPointer.open(electronApp);
  try {
    // A left press on the view is the page's only through main's relay, and
    // main forwards no left move, so the moves start once main was told to
    // park it, not once it moved.
    const told = () => electronApp.evaluate((_e, id) => (globalThis as any).__gwRegistry.entries.get(id)?.hidden === true, urlPaneId);
    await drag(xp, window, 1, from, to, divider, (at) => at.x, ys, told);
  } finally {
    xp.close();
  }
  await gw.waitIdle();
  const after = (await gw.panes()).find((q) => q.id === urlPaneId)!;
  expect(Math.abs(after.x + after.w - to.x), 'the boundary landed at the release').toBeLessThanOrEqual(2);
});
