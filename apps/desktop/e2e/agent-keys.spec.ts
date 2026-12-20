import type { Page } from '@playwright/test';
import { test, expect, homePassword } from './fixtures';
import { Agent, Hand, holding } from './agent';
import { createText, createTile, getGrid, getTile, getTileContent, tileAt } from './oracle';

// An agent's keys on a screen the user handed it (CLAUDE.md, Experience,
// sessions): type and key through the MCP API reach the keyboard's owner
// through its own input path, the rename and the entry modal, the raw editor,
// the canvas, and are refused on a live terminal. Every setup is the node's
// or the user's before the take; once the agent holds the screen only the
// agent acts.

async function hand(window: Page, home: string): Promise<Hand> {
  return holding(window, new Agent(new URL(window.url()).origin, homePassword(home)));
}

test('a rename from the bar: a right press on the name, typing and Enter', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  const door = await createTile(origin, f.gridID, 'door', cx, cy);
  await gw.waitClientTileAt(f.id, cx, cy, door.id);
  await gw.waitIdle();
  const version = Number((await getTile(origin, door.id)).version ?? 0);
  const h = await hand(window, home);
  await h.press({ pane: f.id, tile: door.id });
  let s = await h.press({ title: true }, { button: 'right' });
  expect(s.input?.kind).toBe('rename');
  await h.key('ctrl+a');
  s = await h.type('named by an agent');
  expect(s.input.value).toBe('named by an agent');
  s = await h.key('Enter');
  expect(s.input).toBeUndefined();
  await expect.poll(async () => tileAt(await getGrid(origin, f.gridID), 'door', cx, cy)?.altText).toBe('named by an agent');
  expect(Number((await getTile(origin, door.id)).version ?? 0), 'the rename claimed and bumped the version').toBe(version + 1);
  expect(s.control.state, 'Enter ended no take').toBe('taken');
});

test('a url tile made through the entry modal: the swatch, the address, Enter', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  const h = await hand(window, home);
  let s = await h.press({ circle: true });
  const url = s.menu.items.find((i: any) => i.kind === 'primitive' && i.label === 'url');
  await h.press({ menu: url.index }, { to: { pane: f.id, cell: { x: cx, y: cy } } });
  const made = async () => tileAt(await getGrid(origin, f.gridID), 'url', cx, cy);
  await expect.poll(made).toBeTruthy();
  s = await h.press({ pane: f.id, tile: (await made())!.id });
  expect(s.input?.kind).toBe('entry');
  s = await h.type(`${origin}/wasm_exec.js`);
  expect(s.keyboard.owner).toBe('input');
  s = await h.key('Enter');
  await expect.poll(async () => (await made())?.urlString ?? '').toContain('/wasm_exec.js');
  // A live page now holds the keyboard, and typing goes to it as the
  // user's does (agent-page.spec.ts), the screen still the agent's.
  await expect.poll(async () => (await h.look()).keyboard.owner, { timeout: 15_000 }).toBe('page');
  s = await h.type('x');
  expect(s.keyboard.owner).toBe('page');
  expect(s.control.state).toBe('taken');
});

test('typing into a raw text saves the body, as one edit', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  const text = await createText(origin, f.gridID, cx, cy, 'body\n');
  await gw.waitClientTileAt(f.id, cx, cy, text.id);
  await gw.waitIdle();
  const h = await hand(window, home);
  let s = await h.press({ pane: f.id, tile: text.id });
  if (s.panes.find((p: any) => p.id === f.id).mode !== 'text') s = await h.press({ circle: true });
  expect(s.keyboard.owner).toBe('editor');
  await h.key('End');
  await h.type('typed by an agent');
  await expect.poll(() => getTileContent(origin, text.id), { timeout: 10_000 }).toBe('body\ntyped by an agent');
  // One edit: a single undo takes all of it back.
  const undone = await window.evaluate(() => {
    document.execCommand('undo');
    return (document.getElementById('gw-text-editor') as HTMLTextAreaElement).value;
  });
  expect(undone).toBe('body\n');
});

test("Esc closes the circle menu and ends no take; the agent's Esc is its own", async ({ gw, window, home }) => {
  await gw.enterSource('home');
  await gw.waitIdle();
  const h = await hand(window, home);
  let s = await h.press({ circle: true }, { button: 'right' });
  expect(s.choices?.length, 'the page drew its own circle menu for the agent').toBeGreaterThan(0);
  s = await h.key('Escape');
  expect(s.choices ?? []).toEqual([]);
  expect(s.control.state).toBe('taken');
  await expect(window.locator('#gw-control-box')).toHaveCount(1);
});

test('keys to a live terminal are refused: shells are not an agent\'s', async ({ gw, window, home }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('shell', cx, cy);
  await gw.descendCell(cx, cy);
  await gw.shellAttached();
  await gw.waitIdle();
  const h = await hand(window, home);
  expect((await h.look()).keyboard.owner).toBe('terminal');
  await expect(h.type('echo agent')).rejects.toThrow(/a live terminal holds the keyboard, and shells are not reachable/);
  await expect(h.key('Enter')).rejects.toThrow(/shells are not reachable/);
  await h.release();
  await gw.ascendViaCrumb();
  await expect.poll(async () => (await gw.focused()).textFocus).toBe('');
  await gw.deleteTileCell(cx, cy);
});
