import * as fs from 'node:fs';
import * as path from 'node:path';
import type { Page } from '@playwright/test';
import { test, expect } from './fixtures';
import type { GridwellDriver, MenuItem } from './driver';
import { spawnSync } from 'node:child_process';
import { homeEnv, makeRunDir } from './homes';
import { createText, getTile, getTileContent, handshake, templateCell, tileAt, trashed } from './oracle';

// The templates (Joe, 2026-11-09, 2026-12-02): the + menu's strip holds the
// tiles of home's templates grid above the swatches, drawn as a grid of five
// columns, the copy swatch in its upper left cell, slot 0 the top row's
// rightmost, each row filling leftwards and then the row below; the two sections never share a row, three rows show and the
// rest scroll. A template stays in its slot until it is moved, and a
// left-drag over the slots reorders them. The copy swatch dropped on a tile copies it in; a click on a
// template visits an ephemeral copy and leaves the template as it was; a
// template drags out as its tile does: a left-drag moves it, a right-drag
// copies it, the trashcan deletes it and a shell takes its reference.

// Five roots make seven swatches with home and its trash: two swatch rows.
const ROOTS = ['a', 'b', 'c', 'd', 'e'].map((l) => {
  const root = makeRunDir();
  fs.writeFileSync(path.join(root, 'x.txt'), 'x\n');
  return { root, label: l };
});
// An array value is spelled as a fixture tuple, or Playwright reads its
// second root as the fixture's options.
test.use({ filesRoots: [ROOTS, { option: true }] as any });

// What the node's private tmux shows of a shell, asked the way the node asks
// (shell-paste.spec.ts).
function paneText(home: string, key: string): string {
  const id = /^id:\s*"?([^"\s]+)"?/m.exec(fs.readFileSync(path.join(home, 'server.yaml'), 'utf-8'))?.[1];
  const name = 'gridwell-' + Buffer.from(key).toString('base64url');
  const r = spawnSync('tmux', ['-L', `gridwell-${id}`, 'capture-pane', '-p', '-J', '-t', name], {
    env: { ...process.env, ...homeEnv(home) },
    encoding: 'utf-8',
  });
  return r.status === 0 ? r.stdout : '';
}

async function templatesGrid(window: Page): Promise<string> {
  const id = (await handshake(new URL(window.url()).origin)).templatesGridId ?? '';
  expect(id, 'the handshake names the templates grid').not.toBe('');
  return id;
}

async function openStrip(gw: GridwellDriver): Promise<void> {
  await gw.openMenu();
  await gw.expandSources();
}

async function stripItem(gw: GridwellDriver, pred: (i: MenuItem) => boolean, what: string): Promise<MenuItem> {
  let found: MenuItem | undefined;
  await expect
    .poll(async () => {
      found = (await gw.menu()).items.find(pred);
      return !!found;
    }, { message: `the strip shows ${what}`, timeout: 10_000 })
    .toBe(true);
  return found!;
}

// A press on an item, a move past the threshold, and the release at (x, y).
async function dragItem(window: Page, item: MenuItem, x: number, y: number, button: 'left' | 'right' = 'left'): Promise<void> {
  const m = window.mouse;
  await m.move(item.x + item.w / 2, item.y + item.h / 2);
  await m.down({ button });
  await m.move(item.x + item.w / 2 + 10, item.y + item.h / 2 + 10);
  await m.move(x, y, { steps: 10 });
  await m.up({ button });
}

test('the strip: templates in slots from the top right, then swatches, three rows shown, the rest scrolled', async ({ gw, window }) => {
  const origin = new URL(window.url()).origin;
  const tg = await templatesGrid(window);
  const made: string[] = [];
  for (let i = 0; i < 7; i++) made.push((await createText(origin, tg, ...templateCell(i), `template ${i}`)).id);
  await gw.sources();
  await openStrip(gw);
  await expect.poll(async () => (await gw.menu()).items.filter((i) => i.template).length).toBe(7);
  await expect.poll(async () => (await gw.menu()).items.filter((i) => i.isSwatch).map((i) => i.label), { message: 'every root is a swatch' }).toHaveLength(7);

  const menu = await gw.menu();
  const strip = menu.items.filter((i) => i.strip);
  const templates = strip.filter((i) => i.template);
  const plus = strip.find((i) => i.copySwatch)!;
  const swatches = strip.filter((i) => i.isSwatch);
  const bySlot = (s: number) => templates.find((i) => i.slot === s)!;
  expect(templates.map((i) => i.template), 'every template in the slot it was made in').toEqual(made);
  const s0 = bySlot(0);
  expect(bySlot(1).x, 'slot 1 is left of slot 0').toBeLessThan(s0.x);
  expect(bySlot(1).y).toBe(s0.y);
  expect(bySlot(4).x, 'slot 4 is below slot 0').toBe(s0.x);
  expect(bySlot(4).y).toBeGreaterThan(s0.y);
  expect(Math.max(...templates.map((i) => i.x)), 'slot 0 is the rightmost').toBe(s0.x);
  expect(plus.x + plus.w, 'the copy swatch is left of the top row').toBeLessThanOrEqual(bySlot(3).x);
  expect(plus.x, 'in the first column').toBeGreaterThanOrEqual(menu.templates.x);
  expect(plus.y + plus.h / 2, 'on that row').toBeCloseTo(s0.y + s0.h / 2, 0);
  expect(menu.templates.slots, 'a row of four slots and one of five').toHaveLength(9);
  expect(menu.templates.x + menu.templates.w, 'the grid ends at slot 0').toBeCloseTo(s0.x + s0.w, 0);

  // A row is told by its centre: a slot's cell and the copy swatch share one.
  const rows = (items: MenuItem[]) => [...new Set(items.map((i) => Math.round(i.y + i.h / 2)))].sort((a, b) => a - b);
  const all = rows(strip);
  for (const y of all) {
    const row = strip.filter((i) => Math.round(i.y + i.h / 2) === y);
    expect(row.filter((i) => !i.copySwatch).length, `row ${y} holds at most five`).toBeLessThanOrEqual(5);
    const kinds = new Set(row.map((i) => (i.isSwatch ? 'swatch' : 'template')));
    expect(kinds.size, `row ${y} holds one section`).toBe(1);
  }
  expect(all.length, 'two template rows and two swatch rows').toBe(4);
  expect(Math.max(...templates.map((i) => i.y)), 'the templates sit above the swatches').toBeLessThan(
    Math.min(...swatches.map((i) => i.y)),
  );

  // Three rows show; the fourth lies past the strip's band until scrolled.
  const band = menu.strip;
  const inBand = (i: MenuItem, b: typeof band) => i.y >= b.y - 0.5 && i.y + i.h <= b.y + b.h + 0.5;
  expect(rows(strip.filter((i) => inBand(i, band))).length, 'three rows shown').toBe(3);
  const last = swatches[swatches.length - 1];
  expect(inBand(last, band), 'the last swatch row is scrolled out').toBe(false);
  await window.mouse.move(band.x + band.w / 2, band.y + band.h / 2);
  await window.mouse.wheel(0, 400);
  await expect.poll(async () => (await gw.menu()).strip.scroll, { message: 'the wheel scrolled the strip' }).toBeGreaterThan(0);
  const scrolled = await gw.menu();
  const lastNow = scrolled.items.find((i) => i.isSwatch && i.label === last.label)!;
  expect(inBand(lastNow, scrolled.strip), 'the last swatch row is shown').toBe(true);
  expect((await gw.focused()).gridID, 'the wheel over the menu zoomed nothing behind it').toBeTruthy();
});

// Joe, 2026-12-28: "When I open the menu and click ^ it gets wider", "the +
// should always be in the upper left corner", and "The 5th template creates a
// new row. So the top row remains stable."
test('the open strip is as wide as the folded menu; the fifth template starts a row below and moves nothing', async ({ gw, window }) => {
  const origin = new URL(window.url()).origin;
  const tg = await templatesGrid(window);
  for (let i = 0; i < 4; i++) await createText(origin, tg, ...templateCell(i), `template ${i}`);
  await gw.enterSource('home');
  const home = await gw.focused();
  const cx = Math.round(home.cx);
  const cy = Math.round(home.cy);
  const note = await createText(origin, home.gridID, cx, cy, 'a fifth');
  await gw.waitClientTileAt(home.id, cx, cy, note.id);

  // The band spans the popover, folded or open.
  await gw.openMenu();
  const folded = (await gw.menu()).toggle.w;
  await gw.expandSources();
  const templates = async () => (await gw.menu()).items.filter((i) => i.template);
  await expect.poll(async () => (await templates()).length).toBe(4);
  const before = await gw.menu();
  const four = await templates();
  expect(before.toggle.w, 'the open menu is as wide as the folded one').toBe(folded);
  expect(before.templates.slots, 'one row of four slots').toHaveLength(4);

  const plus = before.items.find((i) => i.copySwatch)!;
  const to = await gw.cellCenter(home.id, cx, cy);
  await dragItem(window, plus, to.x, to.y);
  await gw.waitIdle();
  await openStrip(gw);
  await expect.poll(async () => (await templates()).length, { message: 'the note was copied in' }).toBe(5);
  const after = await gw.menu();
  const five = await templates();
  const s0 = five.find((i) => i.slot === 0)!;
  const fifth = five.find((i) => !four.some((f) => f.template === i.template))!;
  expect([fifth.slot, fifth.x], 'the fifth is rightmost').toEqual([4, s0.x]);
  expect(fifth.y, 'on a row below').toBeGreaterThan(s0.y);
  const places = (items: MenuItem[]) => Object.fromEntries(items.map((i) => [i.template, [i.slot, i.x]]));
  expect(places(five.filter((i) => i !== fifth)), 'the first four kept their columns').toEqual(places(four));
  const plusNow = after.items.find((i) => i.copySwatch)!;
  expect([plusNow.x, plusNow.y - after.templates.y], 'the copy swatch is still upper left').toEqual([plus.x, plus.y - before.templates.y]);
  expect(after.toggle.w, 'and the menu no wider').toBe(folded);
});

// Joe, 2026-12-02: "once a tile is created it never moves", and a left-drag
// hovering between the others slides them away.
test('a template stays in its slot; a new one fills the lowest empty slot; a left-drag in the strip reorders them', async ({ gw, window }) => {
  const origin = new URL(window.url()).origin;
  const tg = await templatesGrid(window);
  const a = await createText(origin, tg, ...templateCell(0), 'a');
  const b = await createText(origin, tg, ...templateCell(1), 'b');
  const c = await createText(origin, tg, ...templateCell(2), 'c');
  await gw.enterSource('home');
  const home = await gw.focused();
  const cx = Math.round(home.cx);
  const cy = Math.round(home.cy);
  const note = await createText(origin, home.gridID, cx, cy, 'a note');
  await gw.waitClientTileAt(home.id, cx, cy, note.id);
  const cells = async () =>
    Object.fromEntries(((await gw.getGrid(tg)).tiles ?? []).map((t) => [t.id, [Number(t.x ?? 0), Number(t.y ?? 0), Number(t.w ?? 0), Number(t.h ?? 0)]]));

  // The trashcan takes b; a and c stay, and a copy fills b's slot.
  await openStrip(gw);
  let item = await stripItem(gw, (i) => i.template === b.id, 'b');
  const m = await gw.menu();
  await dragItem(window, item, m.plusX, m.plusY);
  await gw.waitIdle();
  await expect.poll(async () => Object.keys(await cells()).length, { message: 'b was deleted' }).toBe(2);
  expect(await cells(), 'a and c stayed').toEqual({ [a.id]: [4, 0, 1, 1], [c.id]: [2, 0, 1, 1] });
  await openStrip(gw);
  const plus = await stripItem(gw, (i) => !!i.copySwatch, 'the copy swatch');
  const at = await gw.cellCenter(home.id, cx, cy);
  await dragItem(window, plus, at.x, at.y);
  await gw.waitIdle();
  await expect.poll(async () => Object.keys(await cells()).length, { message: 'the note was copied in' }).toBe(3);
  const n = Object.keys(await cells()).find((id) => id !== a.id && id !== c.id)!;
  expect((await cells())[n], 'the copy took the empty slot 1, one cell').toEqual([3, 0, 1, 1]);

  // c hovered over slot 0: a and the copy slide over while the drag is in
  // flight; Esc puts everything back.
  await openStrip(gw);
  item = await stripItem(gw, (i) => i.template === c.id, 'c');
  const slot = async (s: number) => (await gw.menu()).templates.slots.find((x) => x.slot === s)!;
  const s0 = await slot(0);
  await window.mouse.move(item.x + item.w / 2, item.y + item.h / 2);
  await window.mouse.down();
  await window.mouse.move(item.x + item.w / 2 + 10, item.y + item.h / 2 + 10);
  await window.mouse.move(s0.x + s0.w / 2, s0.y + s0.h / 2, { steps: 8 });
  await expect
    .poll(async () => Object.fromEntries((await gw.menu()).items.filter((i) => i.template).map((i) => [i.template, i.shownSlot])), {
      message: 'the templates between slid over',
    })
    .toEqual({ [a.id]: 1, [n]: 2, [c.id]: 0 });
  await window.keyboard.press('Escape');
  await window.mouse.up();
  await gw.waitIdle();
  expect(await cells(), 'Esc moved nothing').toEqual({ [a.id]: [4, 0, 1, 1], [n]: [3, 0, 1, 1], [c.id]: [2, 0, 1, 1] });
  expect((await gw.menu()).items.filter((i) => i.template).every((i) => i.shownSlot === undefined), 'and the strip shows no move').toBe(true);

  // Released, the moves land, each its own claimed write.
  await openStrip(gw);
  item = await stripItem(gw, (i) => i.template === c.id, 'c');
  await dragItem(window, item, s0.x + s0.w / 2, s0.y + s0.h / 2);
  await gw.waitIdle();
  await expect.poll(cells, { message: 'c took slot 0 and the others slid over' }).toEqual({
    [c.id]: [4, 0, 1, 1],
    [a.id]: [3, 0, 1, 1],
    [n]: [2, 0, 1, 1],
  });

  // A drop on an empty slot takes it and moves nothing else.
  item = await stripItem(gw, (i) => i.template === a.id, 'a');
  const s3 = await slot(3);
  await dragItem(window, item, s3.x + s3.w / 2, s3.y + s3.h / 2);
  await gw.waitIdle();
  await expect.poll(cells, { message: 'a took the empty slot 3 alone' }).toEqual({
    [c.id]: [4, 0, 1, 1],
    [a.id]: [1, 0, 1, 1],
    [n]: [2, 0, 1, 1],
  });
  expect((await gw.menu()).open, 'the menu stayed open').toBe(true);
  const e = await window.evaluate(() => (window as any).__gridwellTest.errors());
  expect(e.notices, 'no notice from the reorder').toHaveLength(0);
});

test('the copy swatch on a text makes a template; a click visits an ephemeral copy, closed into the trash, and leaves it as it was', async ({ gw, window }) => {
  const origin = new URL(window.url()).origin;
  const tg = await templatesGrid(window);
  await gw.enterSource('home');
  const home = await gw.focused();
  const cx = Math.round(home.cx);
  const cy = Math.round(home.cy);
  const text = await createText(origin, home.gridID, cx, cy, 'a note to copy');
  await gw.waitClientTileAt(home.id, cx, cy, text.id);

  await openStrip(gw);
  const plus = await stripItem(gw, (i) => !!i.copySwatch, 'the copy swatch');
  const at = await gw.cellCenter(home.id, cx, cy);
  await dragItem(window, plus, at.x, at.y);
  await gw.waitIdle();
  await expect.poll(async () => ((await gw.getGrid(tg)).tiles ?? []).length, { message: 'the text was copied in' }).toBe(1);
  const tpl = ((await gw.getGrid(tg)).tiles ?? [])[0];
  expect(tpl.kind).toBe('text');
  expect(tpl.id, 'a copy, not the text').not.toBe(text.id);
  expect(tileAt(await gw.getGrid(home.gridID), 'text', cx, cy)?.id, 'the text stayed').toBe(text.id);

  const item = await stripItem(gw, (i) => i.template === tpl.id, 'the new template');
  const before = await getTile(origin, tpl.id);
  const scratch = await gw.scratchGridID('home');
  await window.mouse.click(item.x + item.w / 2, item.y + item.h / 2);
  await expect.poll(async () => (await gw.focused()).textFocus, { timeout: 15_000 }).not.toBe('');
  const visit = (await gw.focused()).textFocus;
  expect(visit, 'the visit is a copy, not the template').not.toBe(tpl.id);
  expect(((await gw.getGrid(scratch)).tiles ?? []).map((t) => t.id), 'the copy is in the scratch grid').toContain(visit);
  await expect.poll(async () => (await gw.barName()).label).toMatch(/ — ephemeral$/);

  await gw.ascendViaCrumb();
  await expect
    .poll(async () => ((await gw.getGrid(scratch)).tiles ?? []).some((t) => t.id === visit), { timeout: 10_000 })
    .toBe(false);
  expect(await getTile(origin, tpl.id), 'the template is byte for byte as it was, its preview included').toEqual(before);

  // The closed visit is in the trash, the same row with its body, and
  // reopens from there as an ordinary tile.
  let row: Awaited<ReturnType<typeof trashed>>;
  await expect
    .poll(async () => !!(row = await trashed(origin, visit)), { message: 'the closed visit is in the trash', timeout: 10_000 })
    .toBe(true);
  expect(await getTileContent(origin, visit), 'its body').toBe('a note to copy');
  await gw.clickSwatch('trash (home)');
  const month = ((await gw.getGrid((await gw.focused()).gridID)).tiles ?? []).find((t) => t.kind === 'door')!;
  await gw.descendCell(Number(month.x ?? 0), Number(month.y ?? 0));
  await expect
    .poll(async () => ((await window.evaluate(() => (window as any).__gridwellTest.paintedText()))[row!.id] ?? '') as string, {
      message: 'the month grid paints the body',
      timeout: 10_000,
    })
    .toContain('a note to copy');
  await gw.descendCell(Number(row!.x ?? 0), Number(row!.y ?? 0));
  await expect.poll(async () => (await gw.focused()).textFocus, { timeout: 15_000 }).toBe(visit);
  await expect.poll(async () => (await gw.barName()).label, { message: 'in the trash it is no visit' }).toBe('a note to copy');
  await gw.ascendViaCrumb();
  await expect.poll(async () => (await gw.focused()).textFocus).toBe('');
  expect(await trashed(origin, visit), 'leaving it in the trash retires nothing').toBeTruthy();
  const e = await window.evaluate(() => (window as any).__gridwellTest.errors());
  expect(e.notices, 'no notice from the round trip').toHaveLength(0);
});

test('a template drags out: left moves it, right copies it, the trashcan deletes it', async ({ gw, window }) => {
  const origin = new URL(window.url()).origin;
  const tg = await templatesGrid(window);
  const moved = await createText(origin, tg, ...templateCell(0), 'moved out');
  const copied = await createText(origin, tg, ...templateCell(1), 'copied out');
  await gw.enterSource('home');
  const home = await gw.focused();
  const cx = Math.round(home.cx);
  const cy = Math.round(home.cy);

  await openStrip(gw);
  let a = await stripItem(gw, (i) => i.template === moved.id, 'the template to move');
  let to = await gw.cellCenter(home.id, cx, cy);
  await dragItem(window, a, to.x, to.y);
  await gw.waitIdle();
  await expect.poll(async () => tileAt(await gw.getGrid(home.gridID), 'text', cx, cy)?.id, { message: 'the left-drag moved it' }).toBe(moved.id);
  expect(((await gw.getGrid(tg)).tiles ?? []).some((t) => t.id === moved.id), 'it left the templates').toBe(false);

  await openStrip(gw);
  a = await stripItem(gw, (i) => i.template === copied.id, 'the template to copy');
  to = await gw.cellCenter(home.id, cx + 1, cy);
  await dragItem(window, a, to.x, to.y, 'right');
  await gw.waitIdle();
  await expect.poll(async () => tileAt(await gw.getGrid(home.gridID), 'text', cx + 1, cy)?.id ?? '', { message: 'the right-drag copied it' }).not.toBe('');
  expect(tileAt(await gw.getGrid(home.gridID), 'text', cx + 1, cy)?.id, 'a copy').not.toBe(copied.id);
  expect(((await gw.getGrid(tg)).tiles ?? []).some((t) => t.id === copied.id), 'the template stayed').toBe(true);

  await openStrip(gw);
  a = await stripItem(gw, (i) => i.template === copied.id, 'the template to delete');
  const menu = await gw.menu();
  await dragItem(window, a, menu.plusX, menu.plusY);
  await gw.waitIdle();
  await expect.poll(async () => ((await gw.getGrid(tg)).tiles ?? []).length, { message: 'the trashcan deleted it' }).toBe(0);
});

test('the copy swatch on a shell copies it in; a template dropped on a shell pastes its reference', async ({ gw, window, home: nodeDir }) => {
  const origin = new URL(window.url()).origin;
  const tg = await templatesGrid(window);
  await gw.enterSource('home');
  const home = await gw.focused();
  const cx = Math.round(home.cx);
  const cy = Math.round(home.cy) - 1;
  await gw.openMenu();
  await gw.dragCreate('shell', cx, cy);
  const shell = tileAt(await gw.getGrid(home.gridID), 'shell', cx, cy)!;
  expect(shell, 'the shell was made').toBeTruthy();

  await openStrip(gw);
  const plus = await stripItem(gw, (i) => !!i.copySwatch, 'the copy swatch');
  const at = await gw.cellCenter(home.id, cx, cy);
  await dragItem(window, plus, at.x, at.y);
  await gw.waitIdle();
  await expect.poll(async () => ((await gw.getGrid(tg)).tiles ?? []).map((t) => t.kind), { message: 'the shell was copied in, not pasted into' }).toEqual(['shell']);

  // A template right-dropped on the shell tile pastes its reference into the
  // tmux and moves nothing.
  const note = await createText(origin, tg, ...templateCell(1), 'a reference');
  await gw.descendCell(cx, cy);
  await gw.shellAttached();
  await gw.ascendViaCrumb();
  await openStrip(gw);
  const item = await stripItem(gw, (i) => i.template === note.id, 'the template to paste');
  await dragItem(window, item, at.x, at.y, 'right');
  await gw.waitIdle();
  expect(((await gw.getGrid(tg)).tiles ?? []).some((t) => t.id === note.id), 'the paste moved nothing').toBe(true);
  const ref = `${origin}/${tg}/${note.id.split('/').pop()}`;
  const key = shell.id.split('/').pop()!;
  await expect
    .poll(() => paneText(nodeDir, key).includes(ref), { message: `the reference ${ref} was pasted`, timeout: 10_000 })
    .toBe(true);
});

test('a click on a door template enters an ephemeral copy of it; leaving retires the copy to the trash', async ({ gw, window }) => {
  const origin = new URL(window.url()).origin;
  const tg = await templatesGrid(window);
  const res = await fetch(`${origin}/gridwell.v1.Gridwell/CreateTile`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1', Cookie: (await window.context().cookies()).map((c) => `${c.name}=${c.value}`).join('; ') },
    body: JSON.stringify({ gridId: tg, tile: { kind: 'door', x: 4, y: 0, w: 1, h: 1, altText: 'a door' } }),
  });
  expect(res.ok, 'the door template was made').toBe(true);
  const door = ((await res.json()) as { tile: { id: string; childGridId: string } }).tile;
  await gw.enterSource('home');
  const home = await gw.focused();
  const scratch = await gw.scratchGridID('home');
  await openStrip(gw);
  const item = await stripItem(gw, (i) => i.template === door.id, 'the door template');
  await window.mouse.click(item.x + item.w / 2, item.y + item.h / 2);
  await gw.waitIdle();
  const copy = ((await gw.getGrid(scratch)).tiles ?? []).find((t) => t.kind === 'door');
  expect(copy, 'the copy is in the scratch grid').toBeTruthy();
  await expect.poll(async () => (await gw.focused()).gridID, { message: "the pane entered the copy's grid" }).toBe(copy!.childGridId);
  expect(copy!.childGridId, 'a deep copy has its own grid').not.toBe(door.childGridId);
  await expect.poll(async () => (await gw.barName()).label).toMatch(/ — ephemeral$/);
  await gw.ascendViaCrumb();
  await expect.poll(async () => (await gw.focused()).gridID).toBe(home.gridID);
  await expect
    .poll(async () => ((await gw.getGrid(scratch)).tiles ?? []).some((t) => t.id === copy!.id), { message: 'leaving retired the copy', timeout: 10_000 })
    .toBe(false);
  await expect
    .poll(async () => (await trashed(origin, copy!.id))?.childGridId, { message: 'the retired copy is in the trash with its grid', timeout: 10_000 })
    .toBe(copy!.childGridId);
  expect(((await gw.getGrid(tg)).tiles ?? []).map((t) => t.id), 'the template stayed').toEqual([door.id]);
});
