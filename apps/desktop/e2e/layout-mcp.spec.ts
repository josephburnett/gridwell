import { test, expect } from './fixtures';
import { tileAt, mcpTool } from './oracle';
import { settle } from './cadence';

// An agent writes the layout of a workspace tile a window has open, through
// the MCP API's write. The window's tree derives from the version it read,
// so its next layout write claims that version, is refused as stale, and the
// window installs the arrangement on disk whole (nav.GestureReconcileLevel):
// the agent's, never overwritten.

test("an agent's layout written under an open workspace replaces the window's tree on its next write", async ({ gw, window }) => {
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
  await gw.waitIdle();
  expect((await gw.panes()).length).toBe(2);

  // The agent reads the layout and writes four panes on its grid, claiming
  // the version it read.
  const read = await mcpTool(gw.origin, 'read_tiles', { ids: [pt.id] });
  const layout = read.tiles[0].layout;
  const place = layout.root.split.a.pane.place;
  const leaf = { pane: { place } };
  const four = {
    root: { split: { dir: 'v', ratio: 0.5, a: { split: { dir: 'h', ratio: 0.5, a: leaf, b: leaf } }, b: { split: { dir: 'h', ratio: 0.5, a: leaf, b: leaf } } } },
  };
  const wrote = await mcpTool(gw.origin, 'write', { items: [{ id: pt.id, layout: four, version: layout.version }] });
  expect(wrote.items[0].verdict, 'the agent wrote the layout').toBe('ok');
  const agents = await gw.getTileContent(pt.id);

  // The window's next arrangement claims the version it read: refused, and
  // the window shows the agent's four panes.
  await gw.splitFocusedPaneVertical();
  await expect
    .poll(async () => (await gw.panes()).length, { message: 'the window shows the arrangement on disk', timeout: 10_000 })
    .toBe(4);
  await gw.waitIdle();
  await settle(window, c.workspaceSaveMs);
  expect(await gw.getTileContent(pt.id), "the agent's arrangement was never overwritten").toBe(agents);
  expect((await gw.panes()).length).toBe(4);
});
