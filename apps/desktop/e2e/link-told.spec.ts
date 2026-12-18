import { test, expect } from './fixtures';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { makeRunDir } from './homes';
import { createDoorToOtherNamespace, createLeafLink, createText, createTile, getTile, updateText, Tile } from './oracle';
import type { Page } from '@playwright/test';
import type { GridwellDriver } from './driver';

// A link on screen shows its target as the target shows itself, and a change
// its target's source learns reaches it with no gesture, wherever the target
// sits: on a far node's home, on this node's files or a far node's, on a grid
// no screen shows (Joe, 2026-12-18: "a link should appear and behave just like
// the real thing").

const ROOT = makeRunDir();
const FAR = makeRunDir();
test.use({
  extraNodes: ['second'],
  filesRoots: [{ root: ROOT, label: 'code' }],
  farFilesRoots: [{ root: FAR, label: 'far code' }],
});

const painted = (window: Page, id: string): Promise<string> =>
  window.evaluate((i: string) => String((window as any).__gridwellTest.paintedText()[i] ?? ''), id);

// A path's key-form id under a node's files: rpc.KeyTileID.
function fileID(node: string, p: string): string {
  return `${node}/~${Buffer.from(p).toString('base64url')}`;
}

async function farRoot(gw: GridwellDriver): Promise<string> {
  const second = (await gw.sources()).find((p) => p.label === 'second')!;
  expect(second?.rootGridID, 'the connection lands').toBeTruthy();
  return second.rootGridID;
}

// A 3x3 link to target beside the focused pane's center, so its body shows.
async function linkHere(gw: GridwellDriver, target: Tile): Promise<Tile> {
  await gw.enterSource('home');
  const f = await gw.focused();
  return createLeafLink(gw.origin, f.gridID, target.id, '', Math.round(f.cx) - 1, Math.round(f.cy) - 1, target.kind, 3);
}

test("a link to a far node's text shows its edit with no gesture", async ({ gw, window }) => {
  const text = await createText(gw.origin, await farRoot(gw), 20, 20, 'far before');
  const l = await linkHere(gw, text);
  await expect.poll(() => painted(window, l.id), { timeout: 10_000 }).toContain('far before');

  await updateText(gw.origin, text.id, Number((await getTile(gw.origin, text.id)).version ?? 0), 'far after');
  await expect
    .poll(() => painted(window, l.id), { message: 'the edit reached the link', timeout: 5_000 })
    .toContain('far after');
});

test("a link to a text on a home grid no screen shows shows its edit", async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const door = await createTile(gw.origin, f.gridID, 'door', 400, 400);
  const text = await createText(gw.origin, String(door.childGridId), 0, 0, 'home before');
  const l = await linkHere(gw, text);
  await expect.poll(() => painted(window, l.id), { timeout: 10_000 }).toContain('home before');

  await updateText(gw.origin, text.id, Number((await getTile(gw.origin, text.id)).version ?? 0), 'home after');
  await expect
    .poll(() => painted(window, l.id), { message: 'the edit reached the link', timeout: 5_000 })
    .toContain('home after');
});

test('a link to a file in a directory no screen shows follows the disk', async ({ gw, window }) => {
  for (const e of fs.readdirSync(ROOT)) fs.rmSync(path.join(ROOT, e), { recursive: true });
  const dir = path.join(ROOT, 'unshown');
  fs.mkdirSync(dir);
  const file = path.join(dir, 'note.txt');
  fs.writeFileSync(file, 'disk before\n');
  const node = (await gw.focused()).gridID.split('/')[0];
  const l = await linkHere(gw, await getTile(gw.origin, fileID(node, file)));
  await expect.poll(() => painted(window, l.id), { timeout: 10_000 }).toContain('disk before');

  fs.writeFileSync(file, 'disk after\n');
  await expect
    .poll(() => painted(window, l.id), { message: 'the disk change reached the link', timeout: 5_000 })
    .toContain('disk after');
});

test("a link to a far node's file follows its disk", async ({ gw, window }) => {
  const far = (await farRoot(gw)).replace(/\/[^/]+$/, '');
  const dir = path.join(FAR, 'unshown');
  fs.mkdirSync(dir, { recursive: true });
  const file = path.join(dir, 'far.txt');
  fs.writeFileSync(file, 'far disk before\n');
  const l = await linkHere(gw, await getTile(gw.origin, fileID(far, file)));
  await expect.poll(() => painted(window, l.id), { timeout: 10_000 }).toContain('far disk before');

  fs.writeFileSync(file, 'far disk after\n');
  await expect
    .poll(() => painted(window, l.id), { message: 'the far disk change reached the link', timeout: 5_000 })
    .toContain('far disk after');
});

test("a door linking a far node's grid previews a tile added there", async ({ gw, window }) => {
  const root = await farRoot(gw);
  await gw.enterSource('home');
  const f = await gw.focused();
  await createDoorToOtherNamespace(gw.origin, f.gridID, root, 'far', Math.round(f.cx), Math.round(f.cy));
  const held = () =>
    window.evaluate((g: string) => Object.keys((window as any).__gridwellTest.gridSigs(g)).length, root);
  await expect.poll(held, { timeout: 10_000 }).toBeGreaterThanOrEqual(0);
  const before = await held();
  await createText(gw.origin, root, 1, 1, 'added on the far node');
  await expect.poll(held, { message: 'the far tile reached the preview', timeout: 5_000 }).toBe(before + 1);
});
