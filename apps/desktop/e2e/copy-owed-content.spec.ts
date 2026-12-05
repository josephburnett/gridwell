import { test, expect } from './fixtures';
import { getTile, tileAt } from './oracle';

// A copy is of the tile as the user left it at the release (Joe, 2026-11-30:
// "I want to capture the *exact* state that tile is in at that moment"). A
// live url's landed address and a text's typed words wait out a debounce
// before they are written, and a copy reads the row the node holds, so a copy
// released inside that window must wait for them: it rides the row's save
// chain behind them (dragdrop.CopyDrawn's readsBytes). The copy is made in a
// grid pane while the tile is open in the pane below it, and the release comes
// straight after the change, inside the debounce.

type Fx = { electronApp: any; window: any; gw: any };

// openBelow makes a tile of kind at the focused grid's center and opens it in
// a pane split below, so the grid pane above shows the tile and its copy.
async function openBelow(gw: any, kind: string) {
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate(kind, cx, cy);
  return { grid: f.gridID as string, top: f.id as string, cx, cy };
}

async function copyLiveURL({ electronApp, window, gw }: Fx, source: string) {
  await gw.enterSource(source);
  const { grid, top, cx, cy } = await openBelow(gw, 'url');
  const liveURL = (paneId: string): Promise<string> =>
    electronApp.evaluate(
      (_e: unknown, id: string) => ((globalThis as any).__gwRegistry.webContentsFor(id)?.getURL() as string) ?? '',
      paneId,
    );
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', `${gw.origin}/wasm_exec.js?h=1`);
  await window.locator('#gw-url-form').evaluate((fm: HTMLFormElement) => fm.requestSubmit());
  await expect.poll(() => liveURL(top), { timeout: 15_000 }).toContain('h=1');
  await gw.middleClickPane();
  await gw.waitIdle();
  await gw.ctrlDescendCell(cx, cy);
  const below = (await gw.focused()).id as string;
  await expect.poll(() => liveURL(below), { timeout: 15_000 }).toContain('h=1');
  const src = tileAt(await gw.getGrid(grid), 'url', cx, cy)!;

  for (const n of [2, 3]) {
    await electronApp.evaluate(
      (_e: unknown, [id, target]: string[]) =>
        (globalThis as any).__gwRegistry.webContentsFor(id).executeJavaScript(`location.href = ${JSON.stringify(target)}`),
      [below, `${gw.origin}/wasm_exec.js?h=${n}`],
    );
    await expect.poll(() => liveURL(below), { timeout: 15_000 }).toContain(`h=${n}`);
  }
  await gw.copyDragAcrossPanes(top, cx, cy, top, cx + 2, cy);
  const copy = tileAt(await gw.getGrid(grid), 'url', cx + 2, cy)!;
  expect(copy, 'the copy landed').toBeTruthy();
  expect(String(copy.urlString), 'the copy is of the page at the release').toContain('h=3');
  expect(String((await getTile(gw.origin, src.id)).urlString), 'the source holds it too').toContain('h=3');
}

test('a copy of a live url tile made inside the settle is of the page at the release', async ({ electronApp, window, gw }) => {
  await copyLiveURL({ electronApp, window, gw }, 'home');
});

test('a copy of a text made while its words are unsaved carries them', async ({ gw, window }) => {
  await gw.enterSource('home');
  const { grid, top, cx, cy } = await openBelow(gw, 'markdown');
  await gw.ctrlDescendCell(cx, cy);
  await gw.waitIdle();
  await window.keyboard.type('typed-before-the-copy');
  await gw.copyDragAcrossPanes(top, cx, cy, top, cx + 2, cy);
  const copy = tileAt(await gw.getGrid(grid), 'text', cx + 2, cy)!;
  expect(copy, 'the copy landed').toBeTruthy();
  expect(await gw.getTileContent(copy.id), 'the copy has the words typed before it').toContain('typed-before-the-copy');
});

test.describe('across a delayed connection', () => {
  test.use({ extraNodes: ['second'], farDelayMs: 100 });
  test('a copy of a far live url tile made inside the settle is of the page at the release', async ({ electronApp, window, gw }) => {
    await copyLiveURL({ electronApp, window, gw }, 'second');
  });
});
