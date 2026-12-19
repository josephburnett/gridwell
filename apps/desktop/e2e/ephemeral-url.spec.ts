import { test, expect } from './fixtures';
import { trashed } from './oracle';

// Clicking the url swatch rather than dragging it opens the url modal, and
// submitting descends into a live url tile created in the off-grid scratch
// grid. The visit places no tile on the visible home grid, goes live as a
// native WebContentsView, and leaves nothing on the scratch grid: the ascent
// sends the visit to the trash, its address kept, with no error surfaced.
test('clicking the menu url swatch descends into an off-grid ephemeral visit', async ({ electronApp, window, gw }) => {
  // An empty grid comes back with no tiles field, since proto3 omits an empty
  // repeated field.
  const tileCount = (g: { tiles?: unknown[] }) => (g.tiles ?? []).length;

  await gw.enterSource('home');
  const scratchGridID = await gw.scratchGridID('home');
  const home = await gw.focused();
  const homeBefore = await gw.getGrid(home.gridID);
  const wcBefore = await electronApp.evaluate(({ webContents }) => webContents.getAllWebContents().length);

  await gw.clickMenuSwatch('url');
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', 'https://example.com/ephemeral');
  await window.locator('#gw-url-form').evaluate((f: HTMLFormElement) => f.requestSubmit());
  await gw.waitIdle();

  // The visit goes live asynchronously, through create, descend, and open
  // stream, so poll until a native view has been placed for it.
  await expect
    .poll(() => electronApp.evaluate(({ webContents }) => webContents.getAllWebContents().length), {
      timeout: 15_000,
    })
    .toBeGreaterThan(wcBefore);

  const scratch = await gw.getGrid(scratchGridID);
  const scratchURLs = (scratch.tiles ?? []).filter(
    (t) => t.kind === 'url' && String(t.urlString ?? '').includes('example.com'),
  );
  expect(scratchURLs, 'one ephemeral url tile in the scratch grid').toHaveLength(1);

  const homeAfter = await gw.getGrid(home.gridID);
  expect(tileCount(homeAfter), 'home grid gained no tile from the visit').toBe(tileCount(homeBefore));

  await gw.middleClickCell(0, 0);
  const back = await gw.focused();
  expect(back.gridID, 'still on the home grid after ascent').toBe(home.gridID);
  const origin = new URL(window.url()).origin;
  await expect
    .poll(async () => String((await trashed(origin, scratchURLs[0].id))?.urlString ?? ''), {
      message: 'the closed visit is in the trash with its address',
      timeout: 10_000,
    })
    .toContain('example.com/ephemeral');
  const homeFinal = await gw.getGrid(home.gridID);
  expect(tileCount(homeFinal), 'ascent leaves the home grid unchanged').toBe(tileCount(homeBefore));
  await expect
    .poll(async () => {
      const sc = await gw.getGrid(scratchGridID);
      return (sc.tiles ?? []).filter((t) => String(t.urlString ?? '').includes('example.com')).length;
    }, { timeout: 10_000 })
    .toBe(0);

  // Neither the delete nor a stray freeze surfaced on the notice row.
  const e = await window.evaluate(() => (window as any).__gridwellTest.errors());
  expect(e.notices, 'no error notices from the ephemeral round trip').toHaveLength(0);
});

// The visit's row is in no grid the client holds until the scratch grid's
// read, which the descent starts, lands; the landing goes live on the row it
// carries, so a read slower than the transition (macos-press, 2026-12-18)
// cannot leave the pane descended with no view.
test('a url visit goes live while the scratch grid read is still out', async ({ electronApp, window, gw }) => {
  await gw.enterSource('home');
  const scratchGridID = await gw.scratchGridID('home');
  const wcBefore = await electronApp.evaluate(({ webContents }) => webContents.getAllWebContents().length);
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  let heldReads = 0;
  await window.route('**/gridwell.v1.Gridwell/GetGrid', async (r) => {
    if ((r.request().postData() ?? '').includes(scratchGridID)) {
      heldReads++;
      await held;
    }
    await r.continue();
  });
  try {
    await gw.clickMenuSwatch('url');
    await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
    await window.fill('#gw-url-input', `${gw.origin}/wasm_exec.js?scratchheld=1`);
    await window.locator('#gw-url-form').evaluate((f: HTMLFormElement) => f.requestSubmit());
    await expect.poll(() => heldReads, { message: 'the descent read the scratch grid' }).toBeGreaterThan(0);
    await expect
      .poll(() => electronApp.evaluate(({ webContents }) => webContents.getAllWebContents().length), {
        message: 'the view is placed with the scratch grid read held',
        timeout: 10_000,
      })
      .toBeGreaterThan(wcBefore);
  } finally {
    release();
  }
  await gw.waitIdle();
  expect((await gw.focused()).textFocus, 'the pane is in the visit').not.toBe('');
});
