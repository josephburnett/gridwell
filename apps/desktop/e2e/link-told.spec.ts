import { test, expect } from './fixtures';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { makeRunDir } from './homes';
import { capturePreview, createDoorToOtherNamespace, createLeafLink, createText, createTile, getTile, handshake, renameTile, templateCell, setContentZoom, setFrozen, setTextScroll, setURLPreview, updateText, Tile } from './oracle';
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

test("a template linking a far node's file follows its disk while the strip shows it", async ({ gw, window }) => {
  const far = (await farRoot(gw)).replace(/\/[^/]+$/, '');
  const dir = path.join(FAR, 'strip');
  fs.mkdirSync(dir, { recursive: true });
  const file = path.join(dir, 'tpl.txt');
  fs.writeFileSync(file, 'strip before\n');
  const tg = (await handshake(gw.origin)).templatesGridId ?? '';
  const target = await getTile(gw.origin, fileID(far, file));
  const l = await createLeafLink(gw.origin, tg, target.id, '', ...templateCell(0), target.kind, 1);
  await gw.openMenu();
  await gw.expandSources();
  const slot = async () => (await painted(window, l.id)).replace(/\s/g, '');
  await expect.poll(slot, { timeout: 10_000 }).toContain('stripbefore');

  fs.writeFileSync(file, 'strip after\n');
  await expect
    .poll(slot, { message: 'the disk change reached the template', timeout: 5_000 })
    .toContain('stripafter');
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

// The rest: a link shows its target's picture, name, mode, scroll, zoom,
// read-only and freeze, its rename renames the target, its pane writes the
// target's framing, and a link to a file that goes reads dead and comes back
// with it; only its dashed border, placement and selection are its own (Joe,
// 2026-12-18: "I agree. fix 1-5. keep 6.").

// PREVIEW is an 8 by 8 JPEG, a preview any client decodes.
const PREVIEW = Buffer.from('/9j/2wCEABALDA4MChAODQ4SERATGCgaGBYWGDEjJR0oOjM9PDkzODdASFxOQERXRTc4UG1RV19iZ2hnPk1xeXBkeFxlZ2MBERISGBUYLxoaL2NCOEJjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY//AABEIAAgACAMBIgACEQEDEQH/xAGiAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+gEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoLEQACAQIEBAMEBwUEBAABAncAAQIDEQQFITEGEkFRB2FxEyIygQgUQpGhscEJIzNS8BVictEKFiQ04SXxFxgZGiYnKCkqNTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqCg4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2dri4+Tl5ufo6ery8/T19vf4+fr/2gAMAwEAAhEDEQA/AKVFFFch9Cf/2Q==', 'base64');

type Drawn = { name: string; mode: string; scrollY: number; zoom: number; readOnly: boolean; frozen: boolean; picture: boolean; outside: boolean };
const drawnAs = (window: Page, id: string): Promise<Drawn | null> =>
  window.evaluate((i: string) => (window as any).__gridwellTest.tilesDrawn()[i] ?? null, id);
const deadOn = (window: Page, grid: string): Promise<string[]> =>
  window.evaluate((g: string) => (window as any).__gridwellTest.deadLinks(g), grid);

// A grid for a target: one of this node's home grids no screen shows, or
// the far node's home.
let doors = 0;
async function targetGrid(gw: GridwellDriver, where: string): Promise<string> {
  if (where === 'far') return farRoot(gw);
  await gw.enterSource('home');
  const f = await gw.focused();
  const door = await createTile(gw.origin, f.gridID, 'door', 400 + doors++, 400);
  return String(door.childGridId);
}

// The node and the root of the files a target sits in.
async function filesOf(gw: GridwellDriver, where: string): Promise<{ node: string; root: string }> {
  if (where === 'far') return { node: (await farRoot(gw)).replace(/\/[^/]+$/, ''), root: FAR };
  return { node: (await gw.focused()).gridID.split('/')[0], root: ROOT };
}

// A 3x3 link to target, named name, beside the focused pane's center.
async function createLinkHere(gw: GridwellDriver, target: Tile, name: string): Promise<Tile> {
  await gw.enterSource('home');
  const f = await gw.focused();
  return createLeafLink(gw.origin, f.gridID, target.id, name, Math.round(f.cx) - 1, Math.round(f.cy) - 1, target.kind, 3);
}

for (const where of ['home', 'far']) {
  test(`a link to a ${where} url shows its picture, its name and its freeze`, async ({ gw, window }) => {
    const url = await createTile(gw.origin, await targetGrid(gw, where), 'url', 0, 0);
    await setURLPreview(gw.origin, url.id, PREVIEW);
    const l = await createLinkHere(gw, url, 'made as');
    await expect
      .poll(async () => (await drawnAs(window, l.id))?.picture, { message: "the target's picture", timeout: 10_000 })
      .toBe(true);

    await renameTile(gw.origin, url.id, `renamed on ${where}`);
    await expect
      .poll(async () => (await drawnAs(window, l.id))?.name, { message: "the target's name", timeout: 5_000 })
      .toBe(`renamed on ${where}`);

    await setFrozen(gw.origin, url.id, true);
    await expect
      .poll(async () => (await drawnAs(window, l.id))?.frozen, { message: "the target's freeze", timeout: 5_000 })
      .toBe(true);
    expect((await getTile(gw.origin, l.id)).urlFrozen, 'the link row stays as it was').toBeFalsy();
  });

  test(`a rename of a link to a ${where} url renames its target`, async ({ gw, window }) => {
    const url = await createTile(gw.origin, await targetGrid(gw, where), 'url', 0, 0);
    await setURLPreview(gw.origin, url.id, PREVIEW);
    await setFrozen(gw.origin, url.id, true);
    const l = await createLinkHere(gw, url, 'made as');
    await expect.poll(async () => (await drawnAs(window, l.id))?.frozen, { timeout: 10_000 }).toBe(true);
    const f = await gw.focused();
    await gw.descendCell(Math.round(f.cx), Math.round(f.cy));
    await gw.waitIdle();
    await gw.clickBarName('right');
    const input = window.locator('#gw-rename-input');
    await expect(input).toBeVisible();
    await input.fill(`typed on ${where}`);
    await input.press('Enter');
    await expect
      .poll(async () => (await getTile(gw.origin, url.id)).altText, { message: 'the target took the name', timeout: 10_000 })
      .toBe(`typed on ${where}`);
    expect((await getTile(gw.origin, l.id)).altText, "the link row keeps its target's last name").toBe(`typed on ${where}`);
    expect((await getTile(gw.origin, l.id)).version, 'and its version').toBe(l.version);
    await gw.ascendViaCrumb();
    await expect.poll(async () => (await drawnAs(window, l.id))?.name, { timeout: 5_000 }).toBe(`typed on ${where}`);
  });

  test(`a link to a ${where} text shows its mode, scroll and zoom, and its pane writes the target's`, async ({ gw, window }) => {
    const body = Array.from({ length: 80 }, (_, i) => `line ${i}`).join('\n');
    const text = await createText(gw.origin, await targetGrid(gw, where), 0, 0, body);
    await setTextScroll(gw.origin, text.id, { x: 0, y: 40, w: 0, h: 0, mode: 'text' });
    await setContentZoom(gw.origin, text.id, 1.5);
    const l = await createLinkHere(gw, text, '');
    await expect
      .poll(async () => JSON.stringify(await drawnAs(window, l.id)), { message: "the target's mode, scroll and zoom", timeout: 10_000 })
      .toContain('"mode":"text","scrollY":40,"zoom":1.5');
    expect((await drawnAs(window, l.id))?.readOnly, 'a text that takes edits').toBe(false);

    const f = await gw.focused();
    await gw.descendCell(Math.round(f.cx), Math.round(f.cy));
    await gw.waitIdle();
    await window.keyboard.press('Control+=');
    await expect
      .poll(async () => Number((await getTile(gw.origin, text.id)).contentZoom ?? 0), { message: 'the zoom went to the target', timeout: 10_000 })
      .toBeCloseTo(1.65, 2);
    await gw.ascendViaCrumb();
    await gw.waitIdle();
    const row = await getTile(gw.origin, l.id);
    expect(Number(row.contentZoom ?? 0), 'the link row keeps no zoom').toBe(0);
    expect(row.textMode ?? '', 'the link row keeps no mode').toBe('');
    expect((await getTile(gw.origin, text.id)).textMode, 'the target keeps its mode').toBe('text');
  });

  for (const kind of ['shell', 'workspace']) {
    test(`a link to a ${where} ${kind} shows its name, a shell its picture, and its rename renames the target`, async ({ gw, window }) => {
      const target = await createTile(gw.origin, await targetGrid(gw, where), kind, 0, 0);
      await renameTile(gw.origin, target.id, `${kind} on ${where}`);
      if (kind === 'shell') await capturePreview(gw.origin, target.id, kind, PREVIEW);
      const l = await createLinkHere(gw, target, 'made as');
      const drawn = async () => (await drawnAs(window, l.id)) ?? ({} as Partial<Drawn>);
      await expect.poll(async () => (await drawn()).name, { message: "the target's name", timeout: 10_000 }).toBe(`${kind} on ${where}`);
      if (kind === 'shell') {
        await expect.poll(async () => (await drawn()).picture, { message: "the target's picture", timeout: 10_000 }).toBe(true);
      }

      const row = await getTile(gw.origin, target.id);
      await renameTile(gw.origin, l.id, `renamed ${kind}`, Number(row.version ?? 0));
      expect((await getTile(gw.origin, target.id)).altText, 'the target took the name').toBe(`renamed ${kind}`);
      await expect.poll(async () => (await drawn()).name, { message: 'the link shows it', timeout: 5_000 }).toBe(`renamed ${kind}`);
      await expect
        .poll(async () => (await getTile(gw.origin, l.id)).altText, { message: 'and keeps it', timeout: 5_000 })
        .toBe(`renamed ${kind}`);
    });
  }

  test(`a pane restored inside a link to a ${where} text opens on its target's mode`, async ({ gw, window }) => {
    const text = await createText(gw.origin, await targetGrid(gw, where), 0, 0, 'line 0\nline 1');
    await setTextScroll(gw.origin, text.id, { x: 0, y: 0, w: 0, h: 0, mode: 'rendered' });
    const l = await createLinkHere(gw, text, '');
    await expect.poll(async () => (await drawnAs(window, l.id))?.mode, { timeout: 10_000 }).toBe('rendered');
    const f = await gw.focused();
    await gw.descendCell(Math.round(f.cx), Math.round(f.cy));
    await gw.waitIdle();
    expect((await gw.focused()).textMode, 'a fresh descent').toBe('rendered');
    await expect
      .poll(() => window.evaluate(() => globalThis.location.pathname), { timeout: (await gw.cadences()).urlUpdateMs * 40 })
      .toContain(l.id.split('/').pop()!);

    await window.reload();
    await window.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
    await expect
      .poll(async () => { try { const p = await gw.focused(); return `${p.textFocus} ${p.textMode}`; } catch { return ''; } },
        { message: "the restored pane is in the link, on its target's mode", timeout: 30_000 })
      .toBe(`${l.id} rendered`);
  });

  test(`a link to a ${where} file shows it read-only, reads dead when it goes and lives when it comes back`, async ({ gw, window }) => {
    const { node, root } = await filesOf(gw, where);
    const dir = path.join(root, `gone-${where}`);
    fs.mkdirSync(dir, { recursive: true });
    const file = path.join(dir, 'kept.txt');
    fs.writeFileSync(file, 'on disk\n');
    fs.chmodSync(file, 0o444);
    const l = await createLinkHere(gw, await getTile(gw.origin, fileID(node, file)), '');
    await expect
      .poll(async () => (await drawnAs(window, l.id))?.readOnly, { message: "the file's read-only", timeout: 10_000 })
      .toBe(true);
    expect((await drawnAs(window, l.id))?.outside, "a link to a file wears a file's colour").toBe(true);

    fs.rmSync(file, { force: true });
    await expect
      .poll(() => deadOn(window, String(l.gridId)), { message: 'the link reads dead', timeout: 10_000 })
      .toContain(l.id);
    expect((await drawnAs(window, l.id))?.name, 'a dead link keeps the last name it had').toBe('kept.txt');

    fs.writeFileSync(file, 'back\n');
    await expect
      .poll(() => deadOn(window, String(l.gridId)), { message: 'the link lives again', timeout: 10_000 })
      .not.toContain(l.id);
    await expect.poll(() => painted(window, l.id), { timeout: 10_000 }).toContain('back');
  });

  test(`a dead link to a ${where} file keeps its last name across a reload`, async ({ gw, window }) => {
    const { node, root } = await filesOf(gw, where);
    const dir = path.join(root, `named-${where}`);
    fs.mkdirSync(dir, { recursive: true });
    const file = path.join(dir, 'page.pdf');
    fs.writeFileSync(file, '%PDF-1.4\n');
    const target = await getTile(gw.origin, fileID(node, file));
    const l = await createLinkHere(gw, target, 'made as');
    const name = async () => (await drawnAs(window, l.id))?.name;
    await expect.poll(name, { message: "the file's name", timeout: 10_000 }).toBe('page.pdf');
    await renameTile(gw.origin, target.id, `kept on ${where}`);
    await expect.poll(name, { message: "the file's new name", timeout: 5_000 }).toBe(`kept on ${where}`);
    await expect
      .poll(async () => (await getTile(gw.origin, l.id)).altText, { message: 'the link keeps it', timeout: 5_000 })
      .toBe(`kept on ${where}`);

    fs.rmSync(file, { force: true });
    await expect.poll(() => deadOn(window, String(l.gridId)), { timeout: 10_000 }).toContain(l.id);
    await window.reload();
    await window.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
    await expect.poll(() => deadOn(window, String(l.gridId)), { message: 'dead after the reload', timeout: 15_000 }).toContain(l.id);
    expect(await name(), 'a dead link keeps its last name across a reload').toBe(`kept on ${where}`);
  });
}
