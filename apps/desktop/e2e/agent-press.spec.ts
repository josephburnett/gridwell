import type { Page } from '@playwright/test';
import { test, expect, homePassword } from './fixtures';
import { Agent, AgentRefusal, Hand, holding } from './agent';
import { createText, createTile, getGrid, getTile, mcpTool, tileAt, trashed } from './oracle';
import { settle } from './cadence';
import type { GridwellDriver } from './driver';

// An agent's pointer on a screen the user handed it (CLAUDE.md, Experience,
// sessions): press and wheel through the MCP API, aimed at what look drew,
// played by the page as the mouse's events into its own handlers. Every
// setup is the node's (the oracle) or the user's before the take; once the
// agent holds the screen only the agent acts, and the user's mouse presses
// nothing but Approve, or takes the screen back.

async function hand(window: Page, home: string): Promise<Hand> {
  return holding(window, new Agent(new URL(window.url()).origin, homePassword(home)));
}

const paneOf = (s: any, id: string) => s.panes.find((p: any) => p.id === id);
const at = async (origin: string, grid: string, kind: string, x: number, y: number) =>
  tileAt(await getGrid(origin, grid), kind, x, y);

// Home's root in the focused pane, with a door and a text the node made, the
// client showing both.
async function homeWith(gw: GridwellDriver, origin: string) {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  const door = await createTile(origin, f.gridID, 'door', cx, cy);
  const text = await createText(origin, f.gridID, cx + 2, cy, 'carried\n');
  await gw.waitClientTileAt(f.id, cx, cy, door.id);
  await gw.waitClientTileAt(f.id, cx + 2, cy, text.id);
  await gw.waitIdle();
  return { f, cx, cy, door, text };
}

test('a press descends through a door and a crumb ascends', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, door } = await homeWith(gw, origin);
  const h = await hand(window, home);
  let s = await h.press({ pane: f.id, tile: door.id });
  expect(paneOf(s, f.id).path).toEqual([door.id]);
  expect((await gw.focused()).placeDepth).toBe(f.placeDepth + 1);
  s = await h.press({ crumb: s.bar.crumbs[0].index });
  expect(paneOf(s, f.id).path ?? []).toEqual([]);
  expect(s.control).toEqual({ state: 'taken', name: 'Claude' });
});

test('a press focuses another pane, a right-drag from an edge splits, a divider drag resizes', async ({ gw, window, home }) => {
  await gw.enterSource('home');
  await gw.splitFocusedPaneVertical();
  await gw.waitIdle();
  const h = await hand(window, home);
  let s = await h.look();
  const unfocused = s.panes.find((p: any) => !p.focused);
  s = await h.press({ pane: unfocused.id });
  expect(paneOf(s, unfocused.id).focused).toBe(true);

  const [a, b] = [...s.panes].sort((x: any, y: any) => x.rect.x - y.rect.x || x.rect.y - y.rect.y);
  const before = a.rect.w;
  s = await h.press({ divider: [a.id, b.id] }, { to: { point: { x: a.rect.x + a.rect.w - 120, y: a.rect.y + a.rect.h / 2 } } });
  expect(paneOf(s, a.id).rect.w).toBeLessThan(before - 60);

  const n = s.panes.length;
  const p = paneOf(s, b.id);
  s = await h.press({ pane: b.id, edge: 'top' }, { button: 'right', to: { point: { x: p.rect.x + p.rect.w / 2, y: p.rect.y + p.rect.h / 2 } } });
  expect(s.panes.length).toBe(n + 1);
});

test('a left-drag moves a tile, a right-drag copies it, ctrl + right-drag links it', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, cx, cy, text } = await homeWith(gw, origin);
  const h = await hand(window, home);
  await h.press({ pane: f.id, tile: text.id }, { to: { pane: f.id, cell: { x: cx + 2, y: cy + 2 } } });
  await expect.poll(async () => (await at(origin, f.gridID, 'text', cx + 2, cy + 2))?.id).toBe(text.id);
  await h.press({ pane: f.id, tile: text.id }, { button: 'right', to: { pane: f.id, cell: { x: cx + 3, y: cy + 2 } } });
  await expect.poll(async () => (await at(origin, f.gridID, 'text', cx + 3, cy + 2))?.id).toBeTruthy();
  expect((await at(origin, f.gridID, 'text', cx + 3, cy + 2))?.link).toBeFalsy();
  await h.press({ pane: f.id, tile: text.id }, { button: 'right', modifiers: ['ctrl'], to: { pane: f.id, cell: { x: cx + 4, y: cy + 2 } } });
  await expect.poll(async () => (await at(origin, f.gridID, 'text', cx + 4, cy + 2))?.linkTargetId).toBe(text.id);
});

test('the + menu opens on the circle and its swatch makes a text', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, cx, cy } = await homeWith(gw, origin);
  const h = await hand(window, home);
  let s = await h.press({ circle: true });
  expect(s.menu, 'the + menu is open').toBeTruthy();
  const item = s.menu.items.find((i: any) => i.kind === 'primitive' && i.label === 'markdown');
  s = await h.press({ menu: item.index }, { to: { pane: f.id, cell: { x: cx - 2, y: cy } } });
  await expect.poll(async () => (await at(origin, f.gridID, 'text', cx - 2, cy))?.id).toBeTruthy();
});

test('shift + press selects a tile and shift + drag sweeps a band', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, cx, cy, door, text } = await homeWith(gw, origin);
  const h = await hand(window, home);
  let s = await h.press({ pane: f.id, tile: text.id }, { modifiers: ['shift'] });
  expect(paneOf(s, f.id).tiles.find((t: any) => t.id === text.id).selected).toBe(true);
  await expect.poll(async () => (await getGrid(origin, f.gridID)).grid?.selection ?? []).toEqual([text.id]);
  s = await h.press({ pane: f.id, cell: { x: cx - 1, y: cy - 1 } }, { modifiers: ['shift'], to: { pane: f.id, cell: { x: cx + 1, y: cy + 1 } } });
  await expect.poll(async () => [...((await getGrid(origin, f.gridID)).grid?.selection ?? [])].sort()).toEqual([door.id, text.id].sort());
});

test('the wheel zooms the pane, and alt + wheel over a door zooms its grid', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, door } = await homeWith(gw, origin);
  const h = await hand(window, home);
  const before = paneOf(await h.look(), f.id).cells.size;
  let s = await h.wheel({ pane: f.id }, -200);
  expect(paneOf(s, f.id).cells.size).toBeGreaterThan(before);
  const zoom = Number((await getTile(origin, door.id)).viewZoom ?? 0);
  s = await h.wheel({ pane: f.id, tile: door.id }, -200, ['alt']);
  await expect.poll(async () => Number((await getTile(origin, door.id)).viewZoom ?? 0), { timeout: 10_000 }).not.toBe(zoom);
  expect(paneOf(s, f.id).cells.size, 'alt zooms only the door').toBe(paneOf(await h.look(), f.id).cells.size);
});

test('a drag to the trashcan deletes the tile', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, text } = await homeWith(gw, origin);
  const h = await hand(window, home);
  await h.press({ pane: f.id, tile: text.id }, { to: { circle: true } });
  await expect.poll(async () => !!(await trashed(origin, text.id)), { timeout: 10_000 }).toBe(true);
});

test('a drop onto a taken cell is refused with its told reason, and a right-drop onto a shell too', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, cx, cy, text } = await homeWith(gw, origin);
  const other = await createText(origin, f.gridID, cx + 2, cy + 1, 'in the way\n');
  const shell = await createTile(origin, f.gridID, 'shell', cx + 2, cy + 2);
  await gw.waitClientTileAt(f.id, cx + 2, cy + 1, other.id);
  await gw.waitClientTileAt(f.id, cx + 2, cy + 2, shell.id);
  await gw.waitIdle();
  const h = await hand(window, home);
  await expect(h.press({ pane: f.id, tile: text.id }, { to: { pane: f.id, cell: { x: cx + 2, y: cy + 1 } } })).rejects.toThrow(
    /refused: that cell is taken/,
  );
  await expect(h.press({ pane: f.id, tile: text.id }, { button: 'right', to: { pane: f.id, tile: shell.id } })).rejects.toThrow(
    /refused: an agent does not paste into a shell/,
  );
  // Each snapped back, and the user was told as a mouse's drop tells them.
  expect((await at(origin, f.gridID, 'text', cx + 2, cy))?.id).toBe(text.id);
  const s = await h.look();
  expect(s.notices.map((n: any) => n.text).join('\n')).toContain('an agent does not paste into a shell');
  expect(s.drag).toBeUndefined();
});

// A long drag, so a spec can end it halfway.
const longDrag = (f: any, text: any) => ({ pane: f.id, tile: text.id });
const farPoint = (s: any, f: any) => {
  const p = paneOf(s, f.id).rect;
  return { point: { x: p.x + 20, y: p.y + p.h - 20 } };
};

test('an agent request that ends mid-drag snaps the drag back', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, cx, cy, text } = await homeWith(gw, origin);
  const h = await hand(window, home);
  const ctl = new AbortController();
  const to = farPoint(await h.look(), f);
  const pressing = h.press(longDrag(f, text), { to }, ctl.signal).catch((e) => e);
  // A few of the drag's frames in: past its press and threshold, far short
  // of its release.
  await window.waitForTimeout(150);
  ctl.abort();
  await pressing;
  await expect.poll(async () => (await h.look()).drag).toBeUndefined();
  await gw.waitIdle();
  expect((await at(origin, f.gridID, 'text', cx + 2, cy))?.id, 'nothing moved').toBe(text.id);
  // The screen is still the agent's, and its next press runs.
  const s = await h.press({ pane: f.id, tile: text.id }, { modifiers: ['shift'] });
  expect(s.control.state).toBe('taken');
});

test("the user's own click mid-command takes the screen back, and acts", async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const { f, cx, cy, door, text } = await homeWith(gw, origin);
  const h = await hand(window, home);
  const pressing = h.press(longDrag(f, text), { to: farPoint(await h.look(), f) }).then(
    () => 'answered',
    (e) => (e instanceof AgentRefusal ? e.text : String(e)),
  );
  await expect.poll(async () => (await h.look()).drag, { timeout: 5_000, intervals: [20] }).toBeTruthy();
  await gw.descendCell(cx, cy);
  expect(await pressing).toMatch(/^taken back/);
  await expect(window.locator('#gw-control-box')).toHaveCount(0);
  await expect.poll(async () => (await gw.focused()).path).toEqual([door.id]);
  expect((await at(origin, f.gridID, 'text', cx + 2, cy))?.id, 'the drag snapped back').toBe(text.id);
  await expect(h.press({ pane: f.id })).rejects.toThrow(/not handed/);
});

test('an open workspace replaced under a command answers once it settles, with the new sight', async ({ gw, window, home }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const wx = Math.round(f.cx);
  const wy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('workspace', wx, wy);
  const ws = tileAt(await gw.getGrid(f.gridID), 'workspace', wx, wy)!;
  const c = await gw.cadences();
  await gw.descendCell(wx, wy);
  await gw.waitIdle();
  await settle(window, c.workspaceSaveMs);
  await gw.splitFocusedPaneVertical();
  await expect
    .poll(async () => (await mcpTool(gw.origin, 'read_tiles', { ids: [ws.id] })).tiles[0].layout?.root?.split, { timeout: 10_000 })
    .toBeTruthy();
  await gw.waitIdle();
  await settle(window, c.workspaceSaveMs);
  const h = await hand(window, home);
  const p = (await h.look()).panes.find((x: any) => x.focused);
  // A long pan across the pane, and another writer's four panes landing
  // while it plays.
  const pressing = h.press({ pane: p.id }, { to: { point: { x: p.rect.x + 10, y: p.rect.y + 10 } } });
  const layout = (await mcpTool(gw.origin, 'read_tiles', { ids: [ws.id] })).tiles[0].layout;
  const leaf = { pane: { place: layout.root.split.a.pane.place } };
  const four = {
    root: { split: { dir: 'v', ratio: 0.5, a: { split: { dir: 'h', ratio: 0.5, a: leaf, b: leaf } }, b: { split: { dir: 'h', ratio: 0.5, a: leaf, b: leaf } } } },
  };
  const wrote = await mcpTool(gw.origin, 'write', { items: [{ id: ws.id, layout: four, version: layout.version }] });
  expect(wrote.items[0].verdict).toBe('ok');
  const s = await pressing;
  expect(s.panes.length, 'the answer is the sight after the adopted layout').toBe(4);
  expect(s.unsettled).toBeUndefined();
});
