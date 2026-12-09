import type { Page } from '@playwright/test';
import { test, expect } from './fixtures';
import { tileAt, Tile } from './oracle';
import type { GridwellDriver, PaneInfo } from './driver';

// A drag held in the pane it was pressed in acts there however far the
// pointer travels: released over another pane, it does not land in that one
// (Joe, 2026-12-09; gesture.Held). One case per drag gesture.Held holds, each
// with two panes side by side on one grid, the right one showing the cells
// past the left one's edge; test/boundary checks every held drag has its case.

type Two = { left: PaneInfo; right: PaneInfo; grid: string; a: Tile; b: Tile; cx: number; cy: number };

async function textTile(gw: GridwellDriver, grid: string, cx: number, cy: number): Promise<Tile> {
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const t = tileAt(await gw.getGrid(grid), 'text', cx, cy)!;
  expect(t, `text tile at ${cx},${cy}`).toBeTruthy();
  return t;
}

// a sits in the left pane and b in the right pane, past the left one's edge
// and off a's row.
async function twoPanes(gw: GridwellDriver): Promise<Two> {
  await gw.enterSource('home');
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy)];
  const a = await textTile(gw, f.gridID, cx - 4, cy);
  const b = await textTile(gw, f.gridID, cx + 5, cy - 2);
  await gw.splitFocusedPaneVertical();
  const [left, right] = (await gw.panes()).slice().sort((p, q) => p.x - q.x);
  await gw.focusPane(left);
  await gw.waitClientTileAt(right.id, cx + 5, cy - 2, b.id);
  return { left, right, grid: f.gridID, a, b, cx, cy };
}

// The grid's cell under the left pane's right edge, as the left pane maps it.
async function edgeCell(gw: GridwellDriver, t: Two): Promise<number> {
  const c0 = await gw.cellCenter(t.left.id, t.cx - 4, t.cy);
  const c1 = await gw.cellCenter(t.left.id, t.cx - 3, t.cy);
  return t.cx - 4 + (t.left.x + t.left.w - c0.x) / (c1.x - c0.x) + 0.5;
}

async function drag(win: Page, from: { x: number; y: number }, to: { x: number; y: number }, button: 'left' | 'right') {
  await win.mouse.move(from.x, from.y);
  await win.mouse.down({ button });
  await win.mouse.move(from.x + 8, from.y + 8);
  await win.mouse.move(to.x, to.y, { steps: 10 });
  await win.mouse.up({ button });
}

const cases: Record<string, (gw: GridwellDriver, win: Page) => Promise<void>> = {
  // A right press outside a tile's center third resizes it; the tile grows to
  // the left pane's edge and no further.
  tileResize: async (gw, win) => {
    const t = await twoPanes(gw);
    const center = await gw.cellCenter(t.left.id, t.cx - 4, t.cy);
    const next = await gw.cellCenter(t.left.id, t.cx - 3, t.cy + 1);
    const corner = { x: center.x + 0.35 * (next.x - center.x), y: center.y + 0.35 * (next.y - center.y) };
    await drag(win, corner, { x: t.right.x + t.right.w * 0.8, y: corner.y }, 'right');
    await gw.waitIdle();
    const after = (await gw.getGrid(t.grid)).tiles!.find((n) => n.id === t.a.id)!;
    const end = Number(after.x ?? 0) + Number(after.w ?? 1);
    expect(Number(after.w ?? 1), 'the tile grew').toBeGreaterThan(1);
    expect(end, 'the tile ends at the left pane edge, not under the pointer').toBeLessThanOrEqual(
      Math.round(await edgeCell(gw, t)),
    );
  },

  // A shift + left-drag sweeps a band in the left pane; past its edge it takes
  // only what the left pane shows.
  band: async (gw, win) => {
    const t = await twoPanes(gw);
    const from = await gw.cellCenter(t.left.id, t.cx - 5, t.cy - 3);
    const to = await gw.cellCenter(t.right.id, t.cx + 6, t.cy + 1);
    await win.keyboard.down('Shift');
    await drag(win, from, to, 'left');
    await win.keyboard.up('Shift');
    await gw.waitIdle();
    await expect
      .poll(async () => (await gw.getGrid(t.grid)).grid?.selection ?? [], { message: 'the band took a alone' })
      .toEqual([t.a.id]);
  },

  // A right-drag from the left pane's bottom edge splits the left pane: the
  // right pane is not across that border, so released over it the split is
  // the left pane's, at the release's height.
  split: async (gw, win) => {
    const t = await twoPanes(gw);
    const x = t.left.x + t.left.w * 0.3;
    await drag(win, { x, y: t.left.y + t.left.h - 5 }, { x: t.right.x + t.right.w * 0.5, y: t.left.y + t.left.h * 0.6 }, 'right');
    await gw.waitIdle();
    const after = await gw.panes();
    expect(after, 'one pane was split').toHaveLength(3);
    const right = after.find((p) => p.id === t.right.id)!;
    expect([right.x, right.y, right.w, right.h], 'the right pane is untouched').toEqual([t.right.x, t.right.y, t.right.w, t.right.h]);
    const made = after.find((p) => p.id !== t.left.id && p.id !== t.right.id)!;
    expect([made.x, made.w], 'the new pane is in the left pane').toEqual([t.left.x, t.left.w]);
  },
};

for (const [name, run] of Object.entries(cases)) {
  test(`a ${name} drag released over another pane acts in the pane it was pressed in`, async ({ gw, window }) => {
    await run(gw, window);
  });
}
