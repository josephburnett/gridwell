import { test, expect } from './fixtures';

// Fixture teardown must complete whatever state a spec ends in. A spec that
// dies mid-body leaves its live tiles attached, and a live shell's tmux server
// outlives the app. These specs end deliberately dirty, and the assertion is
// the teardown itself: each passes only if electronApp.close() settles, which
// it does not while that server holds the app's stdio
// (cli.closeInheritedOnExec), and the leak checks, the sidecar assert and the
// tmux kill, run.

test('a spec ending with a live shell attached does not hang teardown', async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('shell', cx, cy);
  await gw.descendCell(cx, cy);
  await expect
    .poll(() => window.evaluate(() => (window as any).__gridwellTest.shellBuffer()?.renderer ?? ''), {
      timeout: 15_000,
    })
    .toBe('webgl');
  // End here: live shell, descended pane, no cleanup. The crashed-spec state.
});

test('a spec ending with a live url view does not hang teardown', async ({ gw, window, electronApp }) => {
  await gw.enterSource('home');
  const wcBefore = await electronApp.evaluate(({ webContents }) => webContents.getAllWebContents().length);
  await gw.clickMenuSwatch('url');
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', `${gw.origin}/wasm_exec.js?teardown-dirty=1`);
  await window.locator('#gw-url-form').evaluate((f: HTMLFormElement) => f.requestSubmit());
  await gw.waitIdle();
  await expect
    .poll(() => electronApp.evaluate(({ webContents }) => webContents.getAllWebContents().length), {
      timeout: 15_000,
    })
    .toBeGreaterThan(wcBefore);
  // End here: live WebContentsView, no cleanup.
});
