import { test, expect } from './fixtures';
import { tileAt, mcpTool } from './oracle';
import { settle } from './cadence';

// An agent writes the layout of a workspace tile a window has open, through
// the MCP API's write. The event that tells the window the tile changed
// past the version its tree derives from replaces the open tree with the
// arrangement on disk (nav.GestureAdoptLevel, then the reconcile), with no
// gesture: the window shows the agent's, writes nothing back, and its next
// arrangement claims the agent's version and lands.

test("an agent's layout written under an open workspace replaces the window's tree with no gesture", async ({ gw, window }) => {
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
  await settle(window, c.workspaceSaveMs);
  // The window's own write is no other writer's: it replaced nothing.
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

  // No gesture: the window shows the agent's four panes and writes nothing.
  await expect
    .poll(async () => (await gw.panes()).length, { message: 'the open workspace shows the layout on disk', timeout: 10_000 })
    .toBe(4);
  await gw.waitIdle();
  await settle(window, c.workspaceSaveMs);
  expect(await gw.getTileContent(pt.id), "the agent's arrangement was not written over").toBe(agents);

  // The window's tree now derives from the agent's version: its next
  // arrangement lands.
  await gw.splitFocusedPaneVertical();
  await expect
    .poll(() => gw.getTileContent(pt.id), { message: "the window's next arrangement landed", timeout: 10_000 })
    .not.toBe(agents);
  await gw.waitIdle();
  expect((await gw.panes()).length).toBe(5);
});
