import { test, expect } from './fixtures';
import { getTile, getTilePreview, tileAt } from './oracle';

// A copy of a url tile live in another pane is of the page as it is at the
// release (Joe, 2026-11-30: "I want to capture the *exact* state that tile is
// in at that moment"): its address, its trail with that page active, and its
// frame. The title, the trail and the frame reach the row only when a view
// closes, so the copy takes them from the live view first, on the row's save
// chain. The copy then keeps them while the source navigates on.

type Fx = { electronApp: any; window: any; gw: any };

// The mean colour of a JPEG, decoded in the renderer.
async function meanColour(window: any, jpeg: Buffer): Promise<number[]> {
  return window.evaluate(async (b64: string) => {
    const img = await createImageBitmap(await (await fetch('data:image/jpeg;base64,' + b64)).blob());
    const c = new OffscreenCanvas(img.width, img.height);
    const ctx = c.getContext('2d')!;
    ctx.drawImage(img, 0, 0);
    const d = ctx.getImageData(0, 0, img.width, img.height).data;
    const sum = [0, 0, 0];
    for (let i = 0; i < d.length; i += 4) for (let k = 0; k < 3; k++) sum[k] += d[i + k];
    return sum.map((s) => Math.round(s / (d.length / 4)));
  }, jpeg.toString('base64'));
}

async function copyLive({ electronApp, window, gw }: Fx, source: string) {
  const c = await gw.cadences();
  await gw.enterSource(source);
  const f = await gw.focused();
  const grid = f.gridID as string;
  const top = f.id as string;
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  const liveURL = (paneId: string): Promise<string> =>
    electronApp.evaluate(
      (_e: unknown, id: string) => ((globalThis as any).__gwRegistry.webContentsFor(id)?.getURL() as string) ?? '',
      paneId,
    );
  const inPage = (paneId: string, js: string) =>
    electronApp.evaluate(
      (_e: unknown, [id, code]: string[]) => (globalThis as any).__gwRegistry.webContentsFor(id).executeJavaScript(code),
      [paneId, js],
    );

  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', `${gw.origin}/wasm_exec.js?h=1`);
  await window.locator('#gw-url-form').evaluate((fm: HTMLFormElement) => fm.requestSubmit());
  await expect.poll(() => liveURL(top), { timeout: 15_000 }).toContain('h=1');
  // Left once, so the row holds a frame and a title from an earlier page.
  await gw.middleClickPane();
  await gw.waitIdle();
  const src = tileAt(await gw.getGrid(grid), 'url', cx, cy)!;
  expect(Number(src.previewBlobId), 'the close kept a frame').toBeGreaterThan(0);

  await gw.ctrlDescendCell(cx, cy);
  const below = (await gw.focused()).id as string;
  await expect.poll(() => liveURL(below), { timeout: 15_000 }).toContain('h=1');
  const go = async (n: number) => {
    await inPage(below, `location.href = ${JSON.stringify(`${gw.origin}/wasm_exec.js?h=${n}`)}`);
    await expect.poll(() => liveURL(below), { timeout: 15_000 }).toContain(`h=${n}`);
  };
  await go(2);
  await go(3);
  // The page at the release is red, which no earlier frame is.
  await inPage(below, `document.documentElement.style.background = 'rgb(255,0,0)'; document.body.style.background = 'rgb(255,0,0)'; document.body.style.minHeight = '100vh'`);
  await window.waitForTimeout(c.urlAddressMs * 3);
  await gw.waitIdle();

  await gw.copyDragAcrossPanes(top, cx, cy, top, cx + 2, cy);
  const copy = tileAt(await gw.getGrid(grid), 'url', cx + 2, cy)!;
  expect(copy, 'the copy landed').toBeTruthy();
  const atCopy = await getTile(gw.origin, copy.id);
  expect(String(atCopy.urlString), 'the copy is of the page at the release').toContain('h=3');
  const trail = JSON.parse(String(atCopy.urlHistory || '{}'));
  expect(trail.entries?.map((e: any) => e.url.replace(/.*\?/, '')), 'the copy carries the trail to the page').toEqual([
    'h=1',
    'h=2',
    'h=3',
  ]);
  expect(trail.index, 'with the page at the release active').toBe(2);
  const [r, g, b] = await meanColour(window, await getTilePreview(gw.origin, copy.id));
  expect(r > 200 && g < 80 && b < 80, `the copy's frame is the page at the release, mean ${[r, g, b]}`).toBe(true);

  // The source navigates on; the copy keeps the moment.
  await go(4);
  await window.waitForTimeout(c.urlAddressMs * 3);
  await gw.waitIdle();
  const later = await getTile(gw.origin, copy.id);
  expect([later.urlString, later.urlHistory, later.previewBlobId, later.version], 'the copy does not follow the source').toEqual([
    atCopy.urlString,
    atCopy.urlHistory,
    atCopy.previewBlobId,
    atCopy.version,
  ]);

  // Opened, the copy is on that page with its history behind it.
  await gw.focusPane((await gw.panes()).find((p: any) => p.id === top)!);
  await gw.descendCell(cx + 2, cy);
  await expect.poll(() => liveURL(top), { timeout: 15_000 }).toContain('h=3');
  const back = await electronApp.evaluate(
    (_e: unknown, id: string) => (globalThis as any).__gwRegistry.webContentsFor(id).navigationHistory.canGoBack() as boolean,
    top,
  );
  expect(back, 'the copy opens with the trail behind the page').toBe(true);
}

test('a copy of a live url tile is of the page at the release: address, trail and frame', async ({ electronApp, window, gw }) => {
  await copyLive({ electronApp, window, gw }, 'home');
});

test.describe('across a delayed connection', () => {
  test.use({ extraNodes: ['second'], farDelayMs: 100 });
  test('a copy of a far live url tile is of the page at the release: address, trail and frame', async ({ electronApp, window, gw }) => {
    await copyLive({ electronApp, window, gw }, 'second');
  });
});
