import { test, expect } from './fixtures';

// Fixture teardown must complete whatever state a spec ends in. A spec that
// dies mid-body leaves its live tiles attached, and a live shell wedges
// electronApp.close(): the app process exits while the Playwright-side promise
// never settles. The worker is then SIGKILLed at the test timeout, tmux servers
// and the temp node directory leak, and the report gains an unattributed teardown error
// that reads as a flake. These specs end deliberately dirty, and the assertion
// is the teardown itself: each passes only if the fixture cleans up inside the
// test timeout and the leak checks, the sidecar assert and the tmux kill, run.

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
