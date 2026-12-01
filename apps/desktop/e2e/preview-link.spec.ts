import type { Page } from '@playwright/test';
import { test, expect } from './fixtures';
import type { GridwellDriver } from './driver';
import { tileAt } from './oracle';

// A link drawn in a text's rendered preview on a grid opens below on a plain
// click, as the same link does in the descended rendered view: an address as
// an ephemeral visit, a reference under the client's own origin as the place
// it names. The grid pane stays where it is, on the grid, and the text's row
// is not written. A click beside the link still descends, and a drag that
// starts on it still moves the tile.

const WRITES = ['MoveTile', 'CopyTile', 'CreateTile', 'SetTile', 'DeleteTile', 'SetFraming', 'WriteContent'];

interface LinkBox {
  x: number;
  y: number;
  w: number;
  h: number;
  href: string;
}

// A rendered text tile, two cells by one, at the focused pane's center on
// home's root, holding body, left by an ascent so the grid previews it.
async function renderedTile(gw: GridwellDriver, body: string) {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx) - 1;
  const cy = Math.round(f.cy) - 1;
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const created = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
  await gw.resizeTileCell(cx, cy, cx + 2, cy);
  await expect
    .poll(async () => Number((await gw.getGrid(f.gridID)).tiles?.find((t: any) => t.id === created.id)?.w ?? 1))
    .toBe(2);
  await gw.descendCell(cx, cy);
  await gw.pasteText(body);
  await expect.poll(() => gw.getTileContent(created.id), { timeout: 10_000 }).toBe(body);
  await gw.toggleTextMode();
  await gw.ascendViaCrumb();
  await expect
    .poll(async () => (await gw.getGrid(f.gridID)).tiles?.find((t: any) => t.id === created.id)?.textMode ?? '', {
      timeout: 10_000,
    })
    .toBe('rendered');
  await expect.poll(async () => (await gw.focused()).textFocus).toBe('');
  return { id: created.id, gridID: f.gridID, paneID: f.id, cx, cy };
}

function linksOf(window: Page, paneID: string, tileID: string): Promise<LinkBox[]> {
  return window.evaluate(
    ([p, t]) => (window as any).__gridwellTest.renderedLinks(p, t) ?? [],
    [paneID, tileID] as [string, string],
  );
}

async function drawnLink(window: Page, paneID: string, tileID: string, href: string): Promise<LinkBox> {
  await expect
    .poll(async () => (await linksOf(window, paneID, tileID)).some((l) => l.href === href), { timeout: 15_000 })
    .toBe(true);
  const link = (await linksOf(window, paneID, tileID)).find((l) => l.href === href)!;
  // The rect a press reads is where the canvas shows the link's colour
  // (theme.Palette.DocLink, dark or light), so the hook is not its own oracle.
  // The raster taints the canvas, so the pixels come from a screenshot.
  const png = await window.screenshot({ clip: { x: link.x, y: link.y, width: link.w, height: link.h } });
  const inLinkColour = await window.evaluate(async (b64) => {
    const img = new Image();
    img.src = `data:image/png;base64,${b64}`;
    await img.decode();
    const c = document.createElement('canvas');
    c.width = img.width;
    c.height = img.height;
    const ctx = c.getContext('2d')!;
    ctx.drawImage(img, 0, 0);
    const d = ctx.getImageData(0, 0, c.width, c.height).data;
    const near = (i: number, c: number[]) =>
      Math.abs(d[i] - c[0]) + Math.abs(d[i + 1] - c[1]) + Math.abs(d[i + 2] - c[2]) < 60;
    let n = 0;
    for (let i = 0; i < d.length; i += 4) if (near(i, [0x7a, 0x9f, 0xd4]) || near(i, [0x2a, 0x5b, 0xa8])) n++;
    return n;
  }, png.toString('base64'));
  expect(inLinkColour, `the link is drawn in its rect ${JSON.stringify(link)}`).toBeGreaterThan(4);
  return link;
}

// Records every write the page sends from now on.
async function watchWrites(window: Page) {
  const writes: { method: string; body: any }[] = [];
  await window.route('**/gridwell.v1.Gridwell/*', async (r) => {
    const method = r.request().url().split('/').pop() ?? '';
    if (WRITES.includes(method)) writes.push({ method, body: r.request().postDataJSON() ?? {} });
    await r.continue();
  });
  return writes;
}

const namesTile = (w: { body: any }, id: string) =>
  w.body.tileId === id || w.body.tile?.id === id || JSON.stringify(w.body).includes(`"${id}"`);

test('a link in a grid preview opens as a visit below, and the grid and the text stay as they were', async ({
  electronApp,
  gw,
  window,
}) => {
  const href = `${gw.origin}/wasm_exec.js?preview-link=1`;
  const t = await renderedTile(gw, `[away](${href})\n\nplain words after the link`);
  const link = await drawnLink(window, t.paneID, t.id, href);
  const scratch = await gw.scratchGridID('home');

  const c = await gw.cadences();
  await window.waitForTimeout(c.framingSaveMs * 2 + c.textSaveMs * 2);
  const rowBefore = (await gw.getGrid(t.gridID)).tiles?.find((r: any) => r.id === t.id);
  const before = await gw.focused();
  const writes = await watchWrites(window);

  await window.mouse.click(link.x + link.w / 2, link.y + link.h / 2);
  await gw.waitIdle();

  await expect.poll(async () => (await gw.panes()).length, { timeout: 15_000 }).toBe(2);
  const panes = (await gw.panes()).slice().sort((a, b) => a.y - b.y);
  const [upper, lower] = panes;
  expect(upper.id, 'the grid pane is the upper one').toBe(before.id);
  expect(lower.y, 'the new pane sits below').toBeGreaterThan(upper.y);
  await expect
    .poll(
      () =>
        electronApp.evaluate(({ webContents }) =>
          webContents.getAllWebContents().some((w) => w.getURL().includes('preview-link=1')),
        ),
      { timeout: 15_000 },
    )
    .toBe(true);
  await expect
    .poll(async () => {
      const g = await gw.getGrid(scratch);
      return (g.tiles ?? []).filter((r) => String(r.urlString ?? '').includes('preview-link=1')).length;
    }, { timeout: 10_000 })
    .toBe(1);
  await expect.poll(async () => (await gw.panes()).find((p) => p.id === lower.id)?.textFocus ?? '').not.toBe('');

  // The grid pane did not descend, and its view is where it was.
  const after = (await gw.panes()).find((p) => p.id === before.id)!;
  expect(after.textFocus, 'the grid pane did not descend').toBe('');
  expect(after.placeDepth).toBe(before.placeDepth);
  expect(after.gridID).toBe(before.gridID);
  expect(after.cx).toBeCloseTo(before.cx, 6);
  expect(after.cy).toBeCloseTo(before.cy, 6);
  expect(after.zoom).toBeCloseTo(before.zoom, 6);

  await window.waitForTimeout(c.framingSaveMs * 2 + c.textSaveMs * 2);
  await window.unroute('**/gridwell.v1.Gridwell/*');
  const rowAfter = (await gw.getGrid(t.gridID)).tiles?.find((r: any) => r.id === t.id);
  expect(rowAfter, 'the text row was not written').toEqual(rowBefore);
  expect(writes.filter((w) => namesTile(w, t.id)), 'no write names the text').toEqual([]);
  expect(writes.filter((w) => w.method === 'SetFraming'), 'no framing is written').toEqual([]);
});

test('a click beside a preview link descends, and a drag from the link moves the tile', async ({ gw, window }) => {
  const href = `${gw.origin}/wasm_exec.js?preview-beside=1`;
  const t = await renderedTile(gw, `[away](${href})\n\nplain words after the link`);
  const link = await drawnLink(window, t.paneID, t.id, href);

  // A drag that starts on the link is the tile's: it moves.
  const cell =
    (await gw.cellCenter(t.paneID, t.cx, t.cy + 1)).y - (await gw.cellCenter(t.paneID, t.cx, t.cy)).y;
  const from = { x: link.x + link.w / 2, y: link.y + link.h / 2 };
  await gw.leftDragScreen(from.x, from.y, from.x, from.y + 2 * cell);
  await expect
    .poll(async () => Number((await gw.getGrid(t.gridID)).tiles?.find((r: any) => r.id === t.id)?.y ?? 0), {
      timeout: 10_000,
    })
    .toBe(t.cy + 2);
  expect((await gw.panes()).length, 'a drag opens nothing').toBe(1);
  const moved = (await gw.getGrid(t.gridID)).tiles!.find((r: any) => r.id === t.id)!;

  // Beside the link, in the tile's second cell, the click descends.
  const beside = await gw.cellCenter(t.paneID, Number(moved.x ?? 0) + 1, Number(moved.y ?? 0));
  const links = await linksOf(window, t.paneID, t.id);
  expect(
    links.some((l) => beside.x >= l.x && beside.x < l.x + l.w && beside.y >= l.y && beside.y < l.y + l.h),
    'the point beside is on no link',
  ).toBe(false);
  await gw.clickScreen(beside.x, beside.y);
  await expect.poll(async () => (await gw.focused()).textFocus, { timeout: 10_000 }).toBe(t.id);
  expect((await gw.panes()).length, 'the descent opens no pane').toBe(1);
});

test('a reference under the own origin in a grid preview opens its place below', async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const dx = Math.round(f.cx) + 2;
  const dy = Math.round(f.cy) + 2;
  await gw.openMenu();
  await gw.dragCreate('door', dx, dy);
  const door = tileAt(await gw.getGrid(f.gridID), 'door', dx, dy)!;
  expect(door?.childGridId, 'door created').toBeTruthy();
  const href = `${gw.origin}/${door.childGridId}`;

  const t = await renderedTile(gw, `[inside](${href})`);
  const link = await drawnLink(window, t.paneID, t.id, href);
  await window.mouse.click(link.x + link.w / 2, link.y + link.h / 2);
  await gw.waitIdle();

  await expect.poll(async () => (await gw.panes()).length, { timeout: 15_000 }).toBe(2);
  const [upper, lower] = (await gw.panes()).slice().sort((a, b) => a.y - b.y);
  expect(upper.id, 'the grid pane stays on top').toBe(t.paneID);
  expect(upper.textFocus).toBe('');
  expect(upper.gridID).toBe(t.gridID);
  await expect
    .poll(async () => (await gw.panes()).find((p) => p.id === lower.id)?.gridID, { timeout: 10_000 })
    .toBe(door.childGridId);
  const scratch = await gw.scratchGridID('home');
  expect(
    ((await gw.getGrid(scratch)).tiles ?? []).filter((r) => String(r.urlString ?? '').includes(String(door.childGridId))),
    'a reference makes no visit',
  ).toEqual([]);
});
