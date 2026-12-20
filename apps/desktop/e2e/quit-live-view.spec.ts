import * as fs from 'node:fs';
import * as path from 'node:path';
import type { ElectronApplication, Page } from '@playwright/test';
import { test, expect } from './fixtures';
import type { GridwellDriver } from './driver';

// A quit with a live page open stops the node and leaves the client alive to
// the end, whatever the page's renderer did. CI saw both fail: the client
// panicked in its unload on a layout write in flight, and then the app exited
// with the node still running, because the quit tore the views down after the
// window was gone and the app quit on the window's close before the node was
// told.

function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch (err: unknown) {
    return (err as NodeJS.ErrnoException).code !== 'ESRCH';
  }
}

function crashFiles(home: string): string[] {
  const dir = path.join(home, 'dumps');
  return fs.existsSync(dir) ? fs.readdirSync(dir).filter((n) => /^crash-/.test(n)) : [];
}

// goLive makes a url tile dx cells right of the focused pane's centre and goes
// live on it.
async function goLive(app: ElectronApplication, gw: GridwellDriver, window: Page, marker: string, dx: number): Promise<void> {
  const f = await gw.focused();
  const cx = Math.round(f.cx) + dx;
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', `${gw.origin}/wasm_exec.js?${marker}=1`);
  await window.locator('#gw-url-form').evaluate((fm: HTMLFormElement) => fm.requestSubmit());
  await expect
    .poll(() => app.evaluate(({ webContents }, m) => webContents.getAllWebContents().some((w) => w.getURL().includes(m) && !w.isLoadingMainFrame()), marker), {
      timeout: 15_000,
    })
    .toBe(true);
}

// quitAndWatch quits the app as the user does and answers how long the node
// outlived the quit, or null if it was still running after the bound.
async function quitAndWatch(app: ElectronApplication, pid: number, boundMs: number): Promise<number | null> {
  const started = Date.now();
  // The app exits underneath this call, so the evaluate need not settle.
  void app.evaluate(({ app }) => app.quit()).catch(() => {});
  while (Date.now() - started < boundMs) {
    if (!alive(pid)) return Date.now() - started;
    await new Promise((r) => setTimeout(r, 50));
  }
  return null;
}

const sidecarPid = (app: ElectronApplication) => app.evaluate(() => (globalThis as { __gwSidecarPid?: number }).__gwSidecarPid!);

test('a layout write in flight at quit is beaconed and the client does not panic', async ({ electronApp, gw, window, home }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  await gw.openMenu();
  await gw.dragCreate('workspace', Math.round(f.cx), Math.round(f.cy));
  await gw.descendCell(Math.round(f.cx), Math.round(f.cy));
  await expect.poll(() => window.evaluate(() => (window as any).__gridwellTest.workspace().depth)).toBe(1);
  await goLive(electronApp, gw, window, 'gwquitlayout', 2);
  const pid = await sidecarPid(electronApp);
  const p = await gw.focused();
  const y = p.y + p.h / 2;
  // A stopped node holds the split's layout write in flight, so the unload
  // finds it owed and beacons it. The split is driven by hand, since the
  // driver's split waits for the write to land, which goes on the layout's
  // settle.
  process.kill(pid, 'SIGSTOP');
  try {
    await window.mouse.move(p.x + p.w - 5, y);
    await window.mouse.down({ button: 'right' });
    await window.mouse.move(p.x + p.w * 0.6, y, { steps: 10 });
    await window.mouse.up({ button: 'right' });
    await expect.poll(() => gw.panes().then((ps) => ps.length), { message: 'the split drew' }).toBe(2);
    await new Promise((r) => setTimeout(r, 1500));
    void electronApp.evaluate(({ app }) => app.quit()).catch(() => {});
    await new Promise((r) => setTimeout(r, 500));
  } finally {
    process.kill(pid, 'SIGCONT');
  }
  await expect.poll(() => alive(pid), { timeout: 10_000, message: 'the node stopped' }).toBe(false);
  expect(crashFiles(home), 'the client died in its unload').toEqual([]);
});

test('a quit after the client died with a live page open still stops the node', async ({ electronApp, gw, window }) => {
  await gw.enterSource('home');
  await goLive(electronApp, gw, window, 'gwquitdead', 0);
  const pid = await sidecarPid(electronApp);
  // A dead client closes no surface at unload, so the quit finds the view
  // still live after the window has gone.
  await window.evaluate(() => (window as any).__gridwellTest.panic());
  await expect(window.locator('#gw-boot.failed')).toBeVisible({ timeout: 10_000 });
  const waited = await quitAndWatch(electronApp, pid, 8_000);
  expect(waited, 'the node was still running 8 s after the quit').not.toBeNull();
});
