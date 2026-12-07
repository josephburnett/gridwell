import { test, expect, authHeaders } from './fixtures';
import { tileAt } from '../e2e/oracle';

// Crosses the browser-mode seam: the full core loop, boot, enter home,
// create a tile, descend, type, persist, must work with no Electron shell and no
// window.gridwell bridge, against the same server the desktop uses. The errors()
// hook at the end is the oracle for nothing having degraded silently.
test('the plain-browser client boots, creates, and edits', async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);

  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const created = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
  expect(created, 'markdown tile created from a plain browser').toBeTruthy();

  await gw.descendCell(cx, cy);
  await gw.typeText('written from a plain browser');
  await gw.ascendViaCrumb(); // ascend flushes the text save
  await expect
    .poll(async () => gw.getTileContent(created.id), { timeout: 10_000 })
    .toContain('written from a plain browser');

  // Browser mode must not error its way quietly through the core loop.
  const errs = await window.evaluate(() => (window as any).__gridwellTest.errors());
  expect(errs.notices).toEqual([]);
});

// Shells in a plain browser: the PTY rides a WebSocket on the web API, so a
// browser has the same attach capability the desktop has and the menu offers
// the shell swatch. A shell tile made elsewhere renders here too.
test('the browser offers shell creation and views shell tiles fine', async ({ gw, window, serve }) => {
  await gw.enterSource('home');
  const f = await gw.focused();

  await gw.openMenu();
  const menu = await gw.menu();
  const primitives = menu.items.filter((i: any) => !i.isSwatch).map((i: any) => i.kind);
  expect(primitives, 'url stays creatable in the browser').toContain('url');
  expect(primitives, 'the browser attaches PTYs now — the swatch is offered').toContain('shell');
  await window.keyboard.press("Escape");
  await gw.waitIdle();

  // A shell tile made elsewhere, through the oracle as the desktop would, still
  // lands in this client's world.
  const cx = Math.round(f.cx) + 2;
  const cy = Math.round(f.cy);
  const res = await fetch(`${gw.origin}/gridwell.v1.Gridwell/CreateTile`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1', ...authHeaders(serve) },
    body: JSON.stringify({
      gridId: f.gridID,
      tile: { kind: 'shell', x: cx, y: cy, w: 1, h: 1, altText: 'desktop shell' },
    }),
  });
  expect(res.ok, 'the SERVER still accepts shell creates (policy is unchanged)').toBe(true);
  const made = (await res.json()).tile;
  await expect
    .poll(async () => {
      const sigs = await window.evaluate(
        (gid: string) => (window as any).__gridwellTest.gridSigs(gid),
        f.gridID,
      );
      return Object.keys(sigs).includes(made.id);
    })
    .toBe(true);
});

// Idle means the page has landed, not only that nothing it asked is in
// flight: before the handshake answers nothing has been asked, and a spec's
// first focused() would read a pane with no grid. A loaded runner opens that
// window by chance; holding the handshake opens it every run.
test('idle waits for the handshake, so the focused pane has its grid', async ({ gw, window }) => {
  await window.route('**/gridwell.v1.Gridwell/Handshake', async (r) => {
    await new Promise((res) => setTimeout(res, 1_500));
    await r.continue();
  });
  await window.reload();
  await window.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
  await gw.waitIdle();
  const f = await gw.focused();
  await window.unroute('**/gridwell.v1.Gridwell/Handshake');
  expect(f.gridID, 'the focused pane landed on home').toBe(await gw.swatchGridID('home'));
});
