import { test, expect } from './fixtures';
import { tileAt, writeContent } from './oracle';
import { settle } from './cadence';

// A workspace tile's layout is the user's bytes. Another window rearranges the
// workspace through the web API; this window shows the newer arrangement
// with no gesture (nav.GestureAdoptLevel) rather than overwriting it, and
// its next layout write claims that arrangement's version and lands. A write
// that still claimed the older one is refused (TestReconcile* in client/nav,
// the store's claim tests).

// Four panes on the grid this window's own write anchored on, spelled as the
// client encodes them, so installing it writes nothing back.
function foreignLayout(anchor: string): string {
  const leaf = (id: string) => ({ pane: { id, anchor } });
  return JSON.stringify({
    v: 1,
    root: {
      split: {
        dir: 'v', ratio: 0.5,
        a: { split: { dir: 'h', ratio: 0.5, a: leaf('p1'), b: leaf('p2') } },
        b: { split: { dir: 'h', ratio: 0.5, a: leaf('p3'), b: leaf('p4') } },
      },
    },
    focus: 'p1',
  });
}

test("another window's arrangement is shown with no gesture, and this window's next write claims it", async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const wx = Math.round(f.cx);
  const wy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('workspace', wx, wy);
  const pt = tileAt(await gw.getGrid(f.gridID), 'workspace', wx, wy)!;
  expect(pt, 'the workspace tile persisted').toBeTruthy();

  const c = await gw.cadences();
  await gw.descendCell(wx, wy);
  await gw.waitIdle();
  await settle(window, c.workspaceSaveMs);
  const before = await gw.getTileContent(pt.id);
  await gw.splitFocusedPaneVertical();
  await expect
    .poll(() => gw.getTileContent(pt.id), { message: "this window's own layout write landed", timeout: 10_000 })
    .not.toBe(before);
  const own = await gw.getTileContent(pt.id);
  const anchor = /"anchor":"([^"]+)"/.exec(own)?.[1];
  expect(anchor, `an anchor in ${own}`).toBeTruthy();
  await gw.waitIdle();
  expect((await gw.panes()).length).toBe(2);

  // Another window arranges four panes, claiming the version it read.
  const row = tileAt(await gw.getGrid(f.gridID), 'workspace', wx, wy)!;
  const bytes = foreignLayout(anchor!);
  await writeContent(gw.origin, pt.id, Number(row.version ?? 0), Buffer.from(bytes));

  await expect
    .poll(async () => (await gw.panes()).length, { message: 'the window shows the arrangement on disk', timeout: 10_000 })
    .toBe(4);
  await gw.waitIdle();
  await settle(window, c.workspaceSaveMs);
  expect(await gw.getTileContent(pt.id), 'the newer arrangement was not written over').toBe(bytes);

  // This window's next split claims the newer arrangement and lands.
  await gw.splitFocusedPaneVertical();
  await expect
    .poll(() => gw.getTileContent(pt.id), { message: "this window's next write landed", timeout: 10_000 })
    .not.toBe(bytes);
  expect((await gw.panes()).length).toBe(5);
});
