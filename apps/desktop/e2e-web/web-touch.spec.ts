import { test, expect } from './fixtures';
import { tileAt } from '../e2e/oracle';
import { longPress, longPressDrag, pinch, twoFingerTap } from './touch';
import { installEchoGate, holdEchoFor } from './echo';

// Crosses the touch seam, from client/touchgest through synthetic mouse and
// wheel events into the unchanged gesture engine: real TouchEvents injected over
// CDP must drive the canvas as a finger on a phone would. Each gesture is
// verified against pane and server state, never pixels.

test('touch: tap opens the + menu and descends through a swatch', async ({ gw, window }) => {
  // Boot already sits at home's root, and every namespace lives on the + menu,
  // so the tap gesture is verified against that portal. The descent pushes a
  // frame for the return trip.
  await gw.sources();
  const before = await gw.focused();
  const menu = await gw.menu();
  await window.touchscreen.tap(menu.plusX, menu.plusY);
  await window.waitForFunction(() => (window as any).__gridwellTest.menu().open, null, {
    timeout: 5_000,
  });
  // The swatch section is folded on every opening, and a finger opens it by
  // tapping the chevron strip, which is a press like any other.
  const folded = await gw.menu();
  expect(folded.toggle.present, 'the folded section offers its chevron').toBe(true);
  expect(folded.items.some((i) => i.isSwatch), 'and hides the swatches').toBe(false);
  await window.touchscreen.tap(
    folded.toggle.x + folded.toggle.w / 2,
    folded.toggle.y + folded.toggle.h / 2,
  );
  await window.waitForFunction(
    () => (window as any).__gridwellTest.menu().toggle.expanded,
    null,
    { timeout: 5_000 },
  );
  const open = await gw.menu();
  const swatch = open.items.find((i) => i.isSwatch && i.label === 'home');
  expect(swatch, 'the home swatch is in the + menu').toBeTruthy();
  await window.touchscreen.tap(swatch!.x + swatch!.w / 2, swatch!.y + swatch!.h / 2);
  await gw.waitIdle();
  const f = await gw.focused();
  expect(f.gridID, "tap descended to home's root").toBe(before.gridID);
  expect(f.placeDepth, 'the tap ran the descent (one frame pushed)').toBe(1);
});

test('touch: pinch zooms the focused grid at the pinch midpoint', async ({ gw, window }) => {
  await gw.enterSource('home');
  let f = await gw.focused();
  const z0 = f.zoom;
  const center = { x: f.x + f.w / 2, y: f.y + f.h / 2 };

  await pinch(window, center, 40, 160); // spread: zoom in
  await gw.waitIdle();
  f = await gw.focused();
  expect(f.zoom, 'spread pinch zooms in').toBeGreaterThan(z0);

  const z1 = f.zoom;
  await pinch(window, center, 160, 40); // close: zoom out
  await gw.waitIdle();
  f = await gw.focused();
  expect(f.zoom, 'closing pinch zooms out').toBeLessThan(z1);
});

test('touch: long-press-drag from the right edge splits the pane', async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const before = (await gw.panes()).length;
  const y = f.y + f.h / 2;
  // The same geometry as driver.splitFocusedPaneVertical, by finger. A hold in
  // the right-edge band becomes the right button, then the drag goes mid-pane.
  await longPressDrag(window, { x: f.x + f.w - 5, y }, { x: f.x + f.w * 0.45, y });
  await gw.waitIdle();
  expect((await gw.panes()).length, 'long-press-drag split the pane').toBe(before + 1);
});

// A finger's tile resize is held in the pane it was pressed in, as a mouse's
// is (gesture.Held, e2e/held-drags.spec.ts): dragged over another pane, the
// tile stops at its own pane's edge.
test('touch: a long-press resize dragged over another pane stops at its own pane edge', async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx) - 3, Math.round(f.cy)];
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  await gw.splitFocusedPaneVertical();
  const [left, right] = (await gw.panes()).slice().sort((p, q) => p.x - q.x);
  const center = await gw.cellCenter(left.id, cx, cy);
  const next = await gw.cellCenter(left.id, cx + 1, cy + 1);
  // Outside the tile's center third, so the hold resizes.
  const corner = { x: center.x + 0.35 * (next.x - center.x), y: center.y + 0.35 * (next.y - center.y) };
  await longPressDrag(window, corner, { x: right.x + right.w * 0.8, y: corner.y });
  await gw.waitIdle();
  const t = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
  const edge = cx + (left.x + left.w - center.x) / (next.x - center.x) + 0.5;
  expect(Number(t.w ?? 1), 'the tile grew').toBeGreaterThan(1);
  expect(Number(t.x ?? 0) + Number(t.w ?? 1), 'the tile ends at its pane edge').toBeLessThanOrEqual(Math.round(edge));
});

test('touch: tapping the previous crumb ascends a text descent (#222)', async ({ gw, window }) => {
  // The ascent gesture is the crumb click, and on touch that is a plain tap on
  // the second-to-last chain crumb. The canvas translation routes it as the left
  // mousedown the bar hit-test acts on.
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const pt = await gw.cellCenter(f.id, cx, cy);
  await window.touchscreen.tap(pt.x, pt.y);
  await gw.waitIdle();
  let p = await gw.focused();
  expect(p.textFocus, 'tap descended into the text tile').not.toBe('');

  const bar = await window.evaluate(() => (window as any).__gridwellTest.bar());
  const chain = bar.segments.filter((s: any) => s.kind === 'chain');
  const seg = chain[chain.length - 2];
  await window.touchscreen.tap(seg.x + seg.w / 2, bar.top + bar.height / 2);
  await gw.waitIdle();
  p = await gw.focused();
  expect(p.textFocus, 'crumb tap ascended').toBe('');
});

// The bar's DOM buttons take a finger through the same translation as the
// canvas. The rendered/raw toggle is made by the boot draw, before the canvas
// input is installed, so a tap on it is the cell that reads the touch machine
// from an element made first.
test('touch: a tap on the rendered/raw toggle flips a text descent both ways', async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const pt = await gw.cellCenter(f.id, cx, cy);
  await window.touchscreen.tap(pt.x, pt.y);
  await gw.waitIdle();
  expect((await gw.focused()).textMode, 'a new text opens raw').toBe('text');

  const menu = await gw.menu();
  await window.touchscreen.tap(menu.plusX, menu.plusY);
  await gw.waitIdle();
  expect((await gw.focused()).textMode, 'the tap rendered it').toBe('rendered');
  await window.touchscreen.tap(menu.plusX, menu.plusY);
  await gw.waitIdle();
  expect((await gw.focused()).textMode, 'and the next tap shows it raw again').toBe('text');
  await expect(window.locator('#gw-boot.failed')).toHaveCount(0);
});

test('touch: drag moves a tile; two-finger tap ascends a descent', async ({ gw, window }) => {
  await installEchoGate(window);
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const created = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
  expect(created, 'markdown tile created').toBeTruthy();

  // A one-finger drag is a left drag, so it moves the tile one cell right. Cell
  // centers come from the same hook the mouse specs use.
  const fromPt = await gw.cellCenter(f.id, cx, cy);
  const toPt = await gw.cellCenter(f.id, cx + 1, cy);
  // The move's echo lands after the server oracle answers, as it did twice
  // on the loaded CI runner.
  await holdEchoFor(window, 2_000);
  const s = await window.context().newCDPSession(window);
  await s.send('Input.dispatchTouchEvent', {
    type: 'touchStart',
    touchPoints: [{ x: fromPt.x, y: fromPt.y }],
  });
  const steps = 8;
  for (let i = 1; i <= steps; i++) {
    await s.send('Input.dispatchTouchEvent', {
      type: 'touchMove',
      touchPoints: [
        {
          x: fromPt.x + ((toPt.x - fromPt.x) * i) / steps,
          y: fromPt.y + ((toPt.y - fromPt.y) * i) / steps,
        },
      ],
    });
  }
  await s.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
  await s.detach();
  await gw.waitIdle();
  expect(
    tileAt(await gw.getGrid(f.gridID), 'text', cx + 1, cy),
    'one-finger drag moved the tile on the server',
  ).toBeTruthy();

  // flake, 2026-09-20: the tap acts on the client's cache, which holds the
  // move from the release (cache.Place), while the echo is still held
  // (docs/flake-ledger.md).
  //
  // Tap descends into it; two-finger tap ascends back out.
  expect(
    await window.evaluate(
      ([id, x, y]) => (window as any).__gridwellTest.tileAt(id, x, y),
      [f.id, cx + 1, cy] as [string, number, number],
    ),
    'the client holds the move before its echo',
  ).toBe(created.id);
  await window.touchscreen.tap(toPt.x, toPt.y);
  await gw.waitIdle();
  let p = await gw.focused();
  expect(p.textFocus, 'tap descended into the text tile').not.toBe('');
  await twoFingerTap(window, { x: p.x + p.w / 2, y: p.y + p.h / 2 });
  await gw.waitIdle();
  p = await gw.focused();
  expect(p.textFocus, 'two-finger tap ascended').toBe('');
});

test('touch: a long-press lifted in place toggles the tile in its grid\'s selection', async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const t = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
  expect(t, 'markdown tile created').toBeTruthy();
  await gw.waitClientTileAt(f.id, cx, cy, t.id);
  const pt = await gw.cellCenter(f.id, cx, cy);
  const selection = async () => (await gw.getGrid(f.gridID)).grid?.selection ?? [];

  await longPress(window, pt);
  await gw.waitIdle();
  await expect.poll(selection, { message: 'the hold selected the tile' }).toEqual([t.id]);
  const p = await gw.focused();
  expect(p.textFocus, 'the hold did not descend').toBe('');
  expect(p.placeDepth, 'the hold did not descend').toBe(f.placeDepth);
  const tiles = (await gw.getGrid(f.gridID)).tiles ?? [];
  expect(tiles.filter((n) => n.kind === 'text').length, 'the hold made no copy').toBe(1);

  await longPress(window, pt);
  await gw.waitIdle();
  await expect.poll(selection, { message: 'a second hold toggled it out' }).toEqual([]);
});

// A long-press is the right button and nothing more, wherever it lands: on
// the circle it opens the circle's menu, and no left press follows to open the
// + menu over it.
test('touch: a long-press on the circle opens its menu and nothing else', async ({ gw, window }) => {
  await gw.enterSource('home');
  await longPress(window, await gw.circleCenter());
  const popover = window.locator('#gw-circle-menu');
  await popover.waitFor({ timeout: 5_000 });
  await gw.waitIdle();
  await expect(popover.locator('[data-gw-choice="dump"]'), 'the menu still stands').toBeVisible();
  expect((await gw.menu()).open, 'the hold opened no + menu').toBe(false);
});

// On a crumb in the bar the same hold toggles the tile the crumb stands for,
// through the verdict a shift-click there reaches, and the pane stays put.
test('touch: a long-press lifted in place on a door crumb toggles the door in its grid\'s selection', async ({
  gw,
  window,
}) => {
  await gw.enterSource('home');
  const f0 = await gw.focused();
  const cx = Math.round(f0.cx);
  const cy = Math.round(f0.cy);
  await gw.openMenu();
  await gw.dragCreate('door', cx, cy);
  const door = tileAt(await gw.getGrid(f0.gridID), 'door', cx, cy)!;
  expect(door, 'door created').toBeTruthy();
  await gw.descendCell(cx, cy);
  await expect.poll(async () => (await gw.focused()).gridID).not.toBe(f0.gridID);
  const f1 = await gw.focused();
  const b = await gw.bar();
  const seg = b.segments.find((s) => s.tileID === door.id)!;
  expect(seg, 'the bar has the door crumb').toBeTruthy();
  const pt = { x: seg.x + seg.w / 2, y: b.top + b.height / 2 };
  const selection = async () => (await gw.getGrid(f0.gridID)).grid?.selection ?? [];

  await longPress(window, pt);
  await gw.waitIdle();
  await expect.poll(selection, { message: 'the hold selected the door' }).toEqual([door.id]);
  const p = await gw.focused();
  expect(p.gridID, 'the hold did not ascend').toBe(f1.gridID);
  expect(p.placeDepth, 'the hold did not ascend').toBe(f1.placeDepth);

  await longPress(window, pt);
  await gw.waitIdle();
  await expect.poll(selection, { message: 'a second hold toggled it out' }).toEqual([]);
});

// A touch the system takes (a swipe home, a call, a palm) ends in touchcancel,
// which lets go of the gesture as Esc does (gesture.Escape): a drag snaps
// back, a hold selects nothing, an unclassified touch is no tap, and nothing
// is asked of the node.
test('touch: a cancelled touch commits nothing', async ({ gw, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const t = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
  expect(t, 'markdown tile created').toBeTruthy();
  await gw.waitClientTileAt(f.id, cx, cy, t.id);
  const from = await gw.cellCenter(f.id, cx, cy);
  const to = await gw.cellCenter(f.id, cx + 1, cy);

  const asked: string[] = [];
  await window.route('**/gridwell.v1.Gridwell/{MoveTile,CopyTile,DeleteTile,SetSelection}', async (r: any) => {
    asked.push(r.request().url().split('/').pop());
    await r.continue().catch(() => {});
  });
  const steps = Array.from({ length: 8 }, (_, i) => ({
    x: from.x + ((to.x - from.x) * (i + 1)) / 8,
    y: from.y + ((to.y - from.y) * (i + 1)) / 8,
  }));
  const cancelled = async (holdMs: number, path: { x: number; y: number }[]) => {
    const s = await window.context().newCDPSession(window);
    await s.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [from] });
    if (holdMs) await window.waitForTimeout(holdMs);
    for (const p of path) await s.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [p] });
    await s.send('Input.dispatchTouchEvent', { type: 'touchCancel', touchPoints: [] });
    await s.detach();
    await gw.waitIdle();
  };
  const clientAt = () =>
    window.evaluate(
      ([id, x, y]) => (window as any).__gridwellTest.tileAt(id, x, y),
      [f.id, cx, cy] as [string, number, number],
    );

  await cancelled(0, steps); // a drag
  expect(await clientAt(), 'the dragged tile snapped back').toBe(t.id);
  await cancelled(550, steps); // a long-press drag, a copy
  expect(await clientAt(), 'the copied tile stayed').toBe(t.id);
  await cancelled(550, []); // a hold in place, a select
  await cancelled(0, []); // an unclassified touch, a tap
  const p = await gw.focused();
  expect(p.textFocus, 'no tap descended').toBe('');
  expect(p.placeDepth, 'no tap descended').toBe(f.placeDepth);
  expect(asked, 'nothing was asked of the node').toEqual([]);
  const g = await gw.getGrid(f.gridID);
  expect(tileAt(g, 'text', cx, cy)?.id, 'the tile is where it was').toBe(t.id);
  expect((g.tiles ?? []).filter((n) => n.kind === 'text').length, 'no copy was made').toBe(1);
  expect(g.grid?.selection ?? [], 'nothing was selected').toEqual([]);
});

// A finger on a text shown raw, a live shell, the circle menu, the entry modal
// and a rendered text is the browser's (Joe, 2026-12-06, "Browser's"): no
// one-finger touch there reaches client/touchgest, so a tap, a long-press, a
// long-press drag and a drag make no mouse event of touch.go's and start no
// pane gesture. Every other finger gesture there is as it is today (Joe,
// 2026-12-06, "Leave as is"): on the circle menu, the entry modal and a
// rendered text a two-finger tap reaches no machine either, and a drag on a
// menu row picks nothing; on the raw text and the shell two fingers reach the
// machine, a two-finger tap ascends and a pinch changes nothing. A pinch on
// the circle menu, the entry modal and a rendered text does nothing (Joe,
// 2026-12-17), which web-phone-page.spec.ts sees leave the page unzoomed. The
// device axis (client/touchgest/deviceaxis_test.go, browsers, nothing and
// asToday) counts on this.
test("touch: a finger is the browser's on a raw text, a live shell, the circle menu, the entry modal and a rendered text", async ({
  gw,
  window,
}) => {
  test.setTimeout(240_000);
  // touch.go dispatches its mouse and wheel events itself, so they are the
  // untrusted ones.
  await window.evaluate(() => {
    const w = window as any;
    w.__fingerPresses = [];
    w.__fingerWheels = 0;
    document.addEventListener('mousedown', (e: MouseEvent) => !e.isTrusted && w.__fingerPresses.push(e.button), true);
    document.addEventListener('wheel', (e: WheelEvent) => void (!e.isTrusted && w.__fingerWheels++), true);
  });
  const fingerDrag = async (at: { x: number; y: number }) => {
    const c = await window.context().newCDPSession(window);
    await c.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [at] });
    for (let i = 1; i <= 6; i++) {
      await c.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x: at.x, y: at.y + 5 * i }] });
    }
    await c.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
    await c.detach();
  };
  // place brings the surface on screen, again if a gesture took it down, and
  // answers the point to press. machine is the surface taking two fingers
  // into the machine, the raw text's and the shell's.
  type Pt = { x: number; y: number };
  type Outcome = 'browser' | 'nothing' | 'unchanged' | 'ascends';
  const browsers = async (what: string, place: () => Promise<Pt>, machine: boolean) => {
    const gestures: [string, (at: Pt) => Promise<void>, Outcome][] = [
      ['a long-press', (at) => longPress(window, at), 'browser'],
      ['a long-press drag', (at) => longPressDrag(window, at, { x: at.x, y: at.y + 30 }), 'browser'],
      ['a tap', (at) => window.touchscreen.tap(at.x, at.y), 'browser'],
      ['a drag', fingerDrag, 'browser'],
      ['a spread', (at) => pinch(window, at, 10, 40), machine ? 'unchanged' : 'nothing'],
      ['a pinch', (at) => pinch(window, at, 40, 10), machine ? 'unchanged' : 'nothing'],
      // Last, since on the raw text and the shell it ascends.
      ['a two-finger tap', (at) => twoFingerTap(window, at), machine ? 'ascends' : 'browser'],
    ];
    for (const [name, run, outcome] of gestures) {
      const at = await place();
      const panes = (await gw.panes()).length;
      const f = await gw.focused();
      const scale = await window.evaluate(() => (window as any).visualViewport.scale);
      await window.evaluate(() => ((window as any).__fingerPresses.splice(0), ((window as any).__fingerWheels = 0)));
      await run(at);
      await gw.waitIdle();
      const [presses, wheels] = await window.evaluate(() => [
        (window as any).__fingerPresses.splice(0),
        (window as any).__fingerWheels,
      ]);
      expect(presses, `${name} on ${what} made the machine's presses`).toEqual(outcome === 'ascends' ? [1] : []);
      expect(wheels > 0, `${name} on ${what} made the machine's wheel`).toBe(outcome === 'unchanged');
      expect(
        await window.evaluate(() => {
          const d = (window as any).__gridwellTest.idleDetail();
          return [d.dragging, d.leftResize, d.rightDrag];
        }),
        `${name} on ${what} armed no gesture`,
      ).toEqual([false, false, false]);
      expect((await gw.panes()).length, `${name} on ${what} split or closed no pane`).toBe(panes);
      expect(await window.evaluate(() => (window as any).visualViewport.scale), `${name} on ${what} zoomed no page`).toBe(scale);
      const p = await gw.focused();
      if (outcome === 'ascends') {
        expect([p.id, p.placeDepth, p.textFocus], `${name} on ${what} ascended`).toEqual([f.id, f.placeDepth - 1, '']);
      } else {
        expect([p.id, p.gridID, p.placeDepth, p.textFocus, p.zoom], `${name} on ${what} moved no pane`).toEqual([
          f.id,
          f.gridID,
          f.placeDepth,
          f.textFocus,
          f.zoom,
        ]);
      }
    }
  };
  const middle = (sel: string) => async () => {
    const b = (await window.locator(sel).first().boundingBox())!;
    return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
  };

  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);

  // A finger's press on a row picks it, as the browser's tap and long-press
  // both fire its mousedown; the row is the theme already on.
  const circleMenu = async () => {
    if ((await window.locator('#gw-circle-menu').count()) === 0) {
      await longPress(window, await gw.circleCenter());
      await window.locator('#gw-circle-menu').waitFor({ timeout: 5_000 });
      await gw.waitIdle();
    }
  };
  const row = middle('#gw-circle-menu [data-gw-choice="dark"]');
  await browsers('the circle menu', async () => (await circleMenu(), row()), false);
  // A drag on the other theme's row picks nothing.
  await circleMenu();
  await fingerDrag(await middle('#gw-circle-menu [data-gw-choice="light"]')());
  await gw.waitIdle();
  expect(await gw.theme(), 'a drag on a row picked nothing').toBe('dark');
  await window.keyboard.press('Escape');
  await expect(window.locator('#gw-circle-menu')).toHaveCount(0);
  expect(await gw.theme()).toBe('dark');

  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const rawText = async () => {
    if ((await gw.focused()).textFocus === '') await gw.descendCell(cx, cy);
    await expect.poll(async () => (await gw.focused()).textMode).toBe('text');
    return middle('#gw-text-editor')();
  };
  await browsers('a raw text', rawText, true);
  await rawText();
  await gw.toggleTextMode();
  await expect.poll(async () => (await gw.focused()).textMode).toBe('rendered');
  await browsers('a rendered text', middle('#gw-rendered-view'), false);
  await gw.ascendViaCrumb();
  await expect.poll(async () => (await gw.focused()).textFocus).toBe('');

  await gw.openMenu();
  await gw.dragCreate('url', cx + 1, cy);
  await gw.descendCell(cx + 1, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await browsers('the entry modal', middle('#gw-url-form'), false);
  await window.click('#gw-url-cancel');
  await expect(window.locator('#gw-url-modal.open')).toHaveCount(0);
  await gw.waitIdle();
  if ((await gw.focused()).textFocus !== '') await gw.ascendViaCrumb();

  await gw.openMenu();
  await gw.dragCreate('shell', cx + 2, cy);
  const shell = async () => {
    if ((await gw.focused()).textFocus === '') {
      await gw.descendCell(cx + 2, cy);
      await gw.shellAttached();
    }
    return middle('.gw-shell-host')();
  };
  await browsers('a live shell', shell, true);
  // The two-finger tap ascended; the tile goes, so its tmux dies before
  // teardown.
  await gw.deleteTileCell(cx + 2, cy);
});
