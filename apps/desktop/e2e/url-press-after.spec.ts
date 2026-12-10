import type { ElectronApplication, Page } from '@playwright/test';
import { test, expect, homePassword, loginToken } from './fixtures';
import type { GridwellDriver } from './driver';
import { dumpViaAPI } from './trace';
import { XPointer } from './xpointer';

// A left press in the middle of an unfocused live url pane moves pane focus
// after whatever the pointer did before it over a live view: a scroll, a
// pinch, a right-drag released over another view, over the canvas or outside
// the window, a right-click the page gets, and a press while another window
// is key. Each leaves the client nothing armed (gesture.Press), or the press
// is dropped, and the failure names the gesture/press-dropped record that says
// which. Every input is the OS's own pointer (xpointer.py, macpointer.py), so
// check-mac runs these through the window server as Joe's Mac does (Joe,
// 2026-12-09: on the Mac a click in the middle of a url pane does not move
// focus, and a click toward the edge does).

type Pt = { x: number; y: number };

// goLive makes a url tile in the focused pane, dx cells right of its centre,
// and descends into it, live on a page marker names.
async function goLive(app: ElectronApplication, gw: GridwellDriver, window: Page, marker: string, dx = 0): Promise<void> {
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
    .poll(
      () => app.evaluate(({ webContents }, m) => webContents.getAllWebContents().some((w) => w.getURL().includes(m) && !w.isLoadingMainFrame()), marker),
      { timeout: 15_000 },
    )
    .toBe(true);
}

// twoLive answers two side-by-side live url panes, the right one focused.
async function twoLive(app: ElectronApplication, gw: GridwellDriver, window: Page, marker: string): Promise<{ left: string; right: string }> {
  await gw.enterSource('home');
  await goLive(app, gw, window, `${marker}a`);
  const left = (await gw.focused()).id;
  await gw.splitFocusedPaneVertical();
  await gw.waitIdle();
  await goLive(app, gw, window, `${marker}b`, 1);
  const right = (await gw.focused()).id;
  expect(right, 'the split pane is a second pane').not.toBe(left);
  for (const id of [left, right]) {
    await expect.poll(() => app.evaluate((_e, p) => (globalThis as any).__gwRegistry.viewBoundsFor(p)?.x ?? -1, id), { message: `${id} is live` }).toBeGreaterThanOrEqual(0);
  }
  await gw.waitIdle();
  return { left, right };
}

// middle is the middle of paneId's view, in canvas pixels.
async function middle(app: ElectronApplication, paneId: string): Promise<Pt> {
  const v = await app.evaluate((_e, id) => (globalThis as any).__gwRegistry.viewBoundsFor(id), paneId);
  expect(v && v.x >= 0, `${paneId}'s view is on its pane`).toBe(true);
  return { x: Math.round(v.x + v.width / 2), y: Math.round(v.y + v.height / 2) };
}

// glide moves the pointer from a to b in steps, as a hand does.
async function glide(xp: XPointer, a: Pt, b: Pt, steps = 8): Promise<void> {
  for (let i = 1; i <= steps; i++) await xp.move(a.x + ((b.x - a.x) * i) / steps, a.y + ((b.y - a.y) * i) / steps);
}

// pressLands clicks the left button at the middle of paneId's view and
// asserts pane focus moved there, naming every press the client dropped.
async function pressLands(app: ElectronApplication, gw: GridwellDriver, home: string, xp: XPointer, from: Pt, paneId: string): Promise<void> {
  await gw.waitIdle();
  const at = await middle(app, paneId);
  await glide(xp, from, at);
  await xp.down(1);
  await xp.up(1);
  try {
    await expect.poll(() => gw.focused().then((p) => p.id), { timeout: 5_000 }).toBe(paneId);
  } catch (err) {
    const token = await loginToken(gw.origin, homePassword(home));
    const dropped = (await dumpViaAPI(gw.origin, token)).filter((l) => l.kind === 'press-dropped' || (l.kind === 'press' && l.src === 'gesture'));
    throw new Error(`${(err as Error).message}\npresses the client heard: ${JSON.stringify(dropped.slice(-6))}`);
  }
}

test('a press on a live view lands after a wheel scroll over another view', async ({ electronApp, gw, home, window }) => {
  const { left, right } = await twoLive(electronApp, gw, window, 'gwafterwheel');
  const xp = await XPointer.open(electronApp);
  try {
    const r = await middle(electronApp, right);
    await xp.move(r.x, r.y);
    await xp.wheel(5);
    await xp.wheel(-3);
    await pressLands(electronApp, gw, home, xp, r, left);
  } finally {
    xp.close();
  }
});

test('a press on a live view lands after a pinch (ctrl + wheel) over another view', async ({ electronApp, gw, home, window }) => {
  const { left, right } = await twoLive(electronApp, gw, window, 'gwafterpinch');
  const xp = await XPointer.open(electronApp);
  try {
    const r = await middle(electronApp, right);
    await xp.move(r.x, r.y);
    await xp.ctrl(true);
    try {
      await xp.wheel(-2);
      await xp.wheel(2);
    } finally {
      await xp.ctrl(false);
    }
    await pressLands(electronApp, gw, home, xp, r, left);
  } finally {
    xp.close();
  }
});

// Where a right-drag that starts in the middle of the right view ends: over
// the left view, which swaps the panes; over the bar row, the canvas under no
// pane; or outside the window.
for (const end of ['another view', 'the canvas', 'outside the window'] as const) {
  test(`a press on a live view lands after a right-drag from a view released over ${end}`, async ({ electronApp, gw, home, window }) => {
    if (end === 'outside the window') await gw.resizeWindow(electronApp, 900, 600);
    const { left, right } = await twoLive(electronApp, gw, window, `gwafterright${end.replace(/[^a-z]/g, '')}`);
    const xp = await XPointer.open(electronApp);
    try {
      const r = await middle(electronApp, right);
      const panes = await gw.panes();
      const to =
        end === 'another view'
          ? await middle(electronApp, left)
          : end === 'the canvas'
            ? { x: r.x, y: Math.max(...panes.map((p) => p.y + p.h)) + 6 }
            : { x: 960, y: r.y };
      await xp.move(r.x, r.y);
      await xp.down(3);
      await glide(xp, r, to, 12);
      await xp.up(3);
      await glide(xp, to, r, 4);
      await expect
        .poll(() => window.evaluate(() => (window as any).__gridwellTest.idleDetail().rightDrag), { message: `the right-drag released over ${end} ended` })
        .toBe(false);
      await gw.waitIdle();
      // A swap trades the panes' places; the press goes to whichever is left.
      const target = (await gw.panes()).filter((p) => p.id === left || p.id === right).sort((a, b) => a.x - b.x)[0].id;
      const unfocused = target === (await gw.focused()).id ? (await gw.panes()).find((p) => p.id !== target)!.id : target;
      await pressLands(electronApp, gw, home, xp, r, unfocused);
    } finally {
      xp.close();
    }
  });
}

test('a press on a live view lands after a right-click a view hands its page', async ({ electronApp, gw, home, window }) => {
  const { left, right } = await twoLive(electronApp, gw, window, 'gwafterctx');
  const xp = await XPointer.open(electronApp);
  try {
    const r = await middle(electronApp, right);
    await xp.move(r.x, r.y);
    await xp.down(3);
    await xp.up(3);
    await expect.poll(() => gw.focused().then((p) => p.id), { message: 'the right-click focused its pane' }).toBe(right);
    await pressLands(electronApp, gw, home, xp, r, left);
  } finally {
    xp.close();
  }
});

// Another window holds the keyboard, as another app's would: the first press
// on a view of this window, which is not key, still moves pane focus (CLAUDE.md:
// a click lands on what it hits, in any pane).
test('the first press on a live view of a window that is not key moves pane focus', async ({ electronApp, gw, home, window }) => {
  const { left, right } = await twoLive(electronApp, gw, window, 'gwafterkey');
  const r = await middle(electronApp, right);
  // Opened first: it maps the pointer through the first window's bounds.
  const xp = await XPointer.open(electronApp);
  await electronApp.evaluate(({ BrowserWindow, screen }) => {
    const wa = screen.getPrimaryDisplay().workArea;
    const other = new BrowserWindow({ width: 160, height: 120, x: wa.x + wa.width - 170, y: wa.y + wa.height - 130, show: true });
    (globalThis as any).__gwOther = other;
    other.focus();
  });
  try {
    await expect
      .poll(() => electronApp.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().find((w) => w !== (globalThis as any).__gwOther)!.isFocused()), { message: 'the other window took the keyboard' })
      .toBe(false);
    await pressLands(electronApp, gw, home, xp, r, left);
  } finally {
    xp.close();
    await electronApp.evaluate(() => (globalThis as any).__gwOther?.destroy());
  }
  expect(right).not.toBe(left);
});
