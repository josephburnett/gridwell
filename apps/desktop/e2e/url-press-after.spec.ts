import type { ElectronApplication, Page } from '@playwright/test';
import { test, expect, homePassword, loginToken } from './fixtures';
import type { GridwellDriver } from './driver';
import { dumpViaAPI } from './trace';
import { XPointer } from './xpointer';
import { tileAt } from './oracle';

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

// middle is the middle of paneId's view, in canvas pixels, once it is on its
// pane: a ghost's landing keeps it parked a moment after its gesture.
async function middle(app: ElectronApplication, paneId: string): Promise<Pt> {
  const bounds = () => app.evaluate((_e, id) => (globalThis as any).__gwRegistry.viewBoundsFor(id), paneId);
  await expect.poll(() => bounds().then((v) => v?.x ?? -1), { message: `${paneId}'s view is on its pane` }).toBeGreaterThanOrEqual(0);
  const v = await bounds();
  return { x: Math.round(v.x + v.width / 2), y: Math.round(v.y + v.height / 2) };
}

// HAND_MS is the gap between a hand's moves, a 125 Hz mouse's. A burst of
// moves inside one frame of the press is no hand's: the view's page then
// hears none of them until the release, so a right-drag never becomes one.
const HAND_MS = 8;

// glide moves the pointer from a to b in steps, as a hand does.
async function glide(xp: XPointer, a: Pt, b: Pt, steps = 8): Promise<void> {
  for (let i = 1; i <= steps; i++) {
    await xp.move(a.x + ((b.x - a.x) * i) / steps, a.y + ((b.y - a.y) * i) / steps);
    await new Promise((r) => setTimeout(r, HAND_MS));
  }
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
      await expect
        .poll(() => window.evaluate(() => (window as any).__gridwellTest.idleDetail().rightDrag), { message: 'the right-drag is armed while its button is held', timeout: 2_000 })
        .toBe(true);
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

// The page says a right press became a drag at a move, and main can hear the
// release before that word: the view's input reaches main first, the page's
// word only once the page ran the move (CI, 2026-12-11, the release outside
// the window). Main holds the word it heard until the view's release, and
// the pointer stays outside, so no surface hears it after: the drag ends on
// what main heard last, the release.
test('a right-drag from a view ends when the view said so only after its release', async ({ electronApp, gw, home, window }) => {
  await gw.resizeWindow(electronApp, 900, 600);
  const { left, right } = await twoLive(electronApp, gw, window, 'gwafterlate');
  await electronApp.evaluate(({ ipcMain }) => {
    const g = globalThis as any;
    const ch = 'gw:view-rightdown'; // VIEW.rightdown
    const [word] = ipcMain.listeners(ch) as ((e: any, a: unknown) => void)[];
    ipcMain.removeListener(ch, word);
    ipcMain.on(ch, (e: any, a: unknown) => {
      g.__gwWord = 'held';
      const after = (_ev: unknown, ie: { type: string }) => {
        if (ie.type !== 'mouseUp') return;
        e.sender.removeListener('input-event', after);
        g.__gwWord = 'told';
        word(e, a);
      };
      e.sender.on('input-event', after);
    });
  });
  const word = () => electronApp.evaluate(() => (globalThis as any).__gwWord);
  const xp = await XPointer.open(electronApp);
  try {
    const r = await middle(electronApp, right);
    const past = { x: r.x + 60, y: r.y };
    const out = { x: 960, y: r.y };
    await xp.move(r.x, r.y);
    await xp.down(3);
    await glide(xp, r, past, 6);
    await expect.poll(word, { message: 'the page said the press became a drag' }).toBe('held');
    await glide(xp, past, out, 6);
    await xp.up(3);
    await expect.poll(word, { message: 'main heard the word after the release' }).toBe('told');
    await expect
      .poll(() => window.evaluate(() => (window as any).__gridwellTest.idleDetail().rightDrag), { message: 'the right-drag the view announced after its release ended', timeout: 5_000 })
      .toBe(false);
    await pressLands(electronApp, gw, home, xp, out, left);
  } finally {
    xp.close();
  }
});

// A gesture pressed on the canvas whose release never comes: the press is
// Playwright's, which reaches the root page alone, and no release follows it.
// The OS pointer then moves over the live view of the other pane, or presses
// there with no move, and the gesture ends where it is heard, so the press
// lands. A drag short of its threshold, a pan and a band park only their own
// pane, so the view hears the pointer (EV.pointer, EV.press); the rest park
// every view and the canvas hears it. Each kind is pressed in the grid pane
// on the left: at a text tile's centre, near its corner, on the background,
// at the pane's edge or on the divider.
type Press = { at: 'centre' | 'corner' | 'background' | 'edge' | 'divider'; button: 'left' | 'right'; shift?: boolean; dx: number; armed: string };
const kinds: Record<string, Press> = {
  'left tile drag short of the threshold': { at: 'centre', button: 'left', dx: 1, armed: 'dragging' },
  'left tile drag past the threshold': { at: 'centre', button: 'left', dx: 40, armed: 'dragging' },
  pan: { at: 'background', button: 'left', dx: 40, armed: 'dragging' },
  'band sweep': { at: 'background', button: 'left', shift: true, dx: 40, armed: 'band' },
  'divider resize': { at: 'divider', button: 'left', dx: -30, armed: 'leftResize' },
  'right copy short of the threshold': { at: 'centre', button: 'right', dx: 1, armed: 'rightDrag' },
  'right copy past the threshold': { at: 'centre', button: 'right', dx: 40, armed: 'rightDrag' },
  'tile resize': { at: 'corner', button: 'right', dx: 20, armed: 'rightDrag' },
  swap: { at: 'background', button: 'right', dx: 40, armed: 'rightDrag' },
  split: { at: 'edge', button: 'right', dx: 60, armed: 'rightDrag' },
};

for (const [kind, k] of Object.entries(kinds)) {
  for (const then of ['moves over', 'presses']) {
    test(`a ${kind} whose release is lost ends when the pointer ${then} a live view`, async ({ electronApp, gw, home, window }) => {
      await gw.enterSource('home');
      await gw.splitFocusedPaneVertical();
      await gw.waitIdle();
      await goLive(electronApp, gw, window, `gwlost${kind.replace(/[^a-z]/g, '')}${then.length}`, 1);
      const view = (await gw.focused()).id;
      const grid = (await gw.panes()).find((p) => p.id !== view)!;
      await gw.focusPane(grid);
      const cx = Math.round(grid.cx);
      const cy = Math.round(grid.cy);
      await gw.openMenu();
      await gw.dragCreate('markdown', cx, cy);
      const tile = tileAt(await gw.getGrid(grid.gridID), 'text', cx, cy)!;
      expect(tile, 'the text tile landed').toBeTruthy();
      await gw.waitClientTileAt(grid.id, cx, cy, tile.id);
      // An open menu parks every live view.
      const menu = await gw.menu();
      if (menu.open) await window.mouse.click(menu.plusX, menu.plusY);
      await expect.poll(() => gw.menu().then((m) => m.open), { message: 'the menu closed' }).toBe(false);
      await gw.waitIdle();
      const [tx, ty, tw, th] = [Number(tile.x ?? 0), Number(tile.y ?? 0), Number(tile.w ?? 1), Number(tile.h ?? 1)];
      const c0 = await gw.cellCenter(grid.id, tx, ty);
      const cell = (await gw.cellCenter(grid.id, tx + 1, ty)).x - c0.x;
      const top = { x: c0.x - cell / 2, y: c0.y - cell / 2 };
      const p = (await gw.panes()).find((q) => q.id === grid.id)!;
      const at = {
        centre: { x: top.x + (tw * cell) / 2, y: top.y + (th * cell) / 2 },
        corner: { x: top.x + cell * 0.15, y: top.y + cell * 0.15 },
        background: { x: p.x + p.w * 0.25, y: p.y + p.h * 0.85 },
        edge: { x: p.x + 4, y: p.y + p.h * 0.6 },
        divider: { x: p.x + p.w - 3, y: p.y + p.h * 0.6 },
      }[k.at];
      expect(
        k.at !== 'background' || at.x < top.x || at.y > top.y + th * cell,
        `the background press at ${JSON.stringify(at)} misses the tile at ${JSON.stringify(top)}`,
      ).toBe(true);
      const xp = await XPointer.open(electronApp);
      try {
        const v = await middle(electronApp, view);
        await xp.move(v.x, v.y);
        await gw.waitIdle();
        if (k.shift) await window.keyboard.down('Shift');
        await window.mouse.move(at.x, at.y);
        await window.mouse.down({ button: k.button });
        await window.mouse.move(at.x + k.dx / 2, at.y);
        await window.mouse.move(at.x + k.dx, at.y);
        if (k.shift) await window.keyboard.up('Shift');
        expect(await window.evaluate(() => (window as any).__gridwellTest.idleDetail()), `the ${kind} armed`).toMatchObject({ [k.armed]: true });
        if (then === 'presses') {
          // Where the pointer already is: no move comes before the press.
          await xp.down(1);
          await xp.up(1);
          await expect.poll(() => gw.focused().then((f) => f.id), { message: `the press after the ${kind} moved pane focus`, timeout: 5_000 }).toBe(view);
          return;
        }
        await glide(xp, v, { x: v.x + 20, y: v.y + 20 }, 4);
        await expect
          .poll(() => window.evaluate(() => { const d = (window as any).__gridwellTest.idleDetail(); return d.dragging || d.leftResize || d.rightDrag || d.band; }), {
            message: `the ${kind} ended at the pointer the view heard`,
            timeout: 5_000,
          })
          .toBe(false);
        await pressLands(electronApp, gw, home, xp, { x: v.x + 20, y: v.y + 20 }, view);
      } finally {
        xp.close();
        await window.mouse.up({ button: k.button });
      }
    });
  }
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
