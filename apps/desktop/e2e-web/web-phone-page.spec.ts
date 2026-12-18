import type { CDPSession, Page } from '@playwright/test';
import { test, expect } from './fixtures';
import { longPress, pinch } from './touch';

// The page never zooms and never scrolls (Joe, 2026-12-17: "when I punch in a
// browser on the web ui sometimes it zooms the grid. sometimes zooms the
// *page* ... when I type text elements end up much larger. and sometimes the
// grid is offset and I have to "scroll" to recenter the whole ui"). A phone's
// browser zooms and pans the page where desktop Chromium with touch does not,
// so these run in Chromium's mobile emulation, a phone-shaped context whose
// visual viewport a pinch can zoom. Every gesture on every surface, focusing
// and dismissing every typing surface, and a keyboard-sized shrink of the
// viewport leave the page as it was: unzoomed, unscrolled, the canvas filling
// the viewport.

const phone = { width: 390, height: 664 };
test.use({ isMobile: true, hasTouch: true, viewport: phone, deviceScaleFactor: 3 });

type Pt = { x: number; y: number };

// What the browser holds of the page's place on screen.
const pageState = (window: Page) =>
  window.evaluate(() => {
    const vv = globalThis.visualViewport!;
    const doc = document.scrollingElement!;
    const c = document.getElementById('canvas')!.getBoundingClientRect();
    return {
      scale: vv.scale,
      offset: [vv.offsetLeft, vv.offsetTop],
      window: [globalThis.scrollX, globalThis.scrollY],
      document: [doc.scrollLeft, doc.scrollTop],
      canvas: [c.left, c.top, c.width, c.height],
      viewport: [0, 0, vv.width, vv.height],
    };
  });

async function expectStill(window: Page, what: string): Promise<void> {
  // A page zoom or scroll the browser animates settles within a few frames.
  await window.waitForTimeout(150);
  const s = await pageState(window);
  expect.soft(
    { scale: s.scale, offset: s.offset, window: s.window, document: s.document },
    `${what}: the page is unzoomed and unscrolled`,
  ).toEqual({ scale: 1, offset: [0, 0], window: [0, 0], document: [0, 0] });
  expect.soft(s.canvas, `${what}: the canvas fills the viewport`).toEqual(s.viewport);
}

async function touches(window: Page, run: (s: CDPSession) => Promise<void>): Promise<void> {
  const s = await window.context().newCDPSession(window);
  await run(s);
  await s.detach();
}

const doubleTap = async (window: Page, at: Pt) => {
  await window.touchscreen.tap(at.x, at.y);
  await window.waitForTimeout(60);
  await window.touchscreen.tap(at.x, at.y);
};

// Two fingers 40 px apart travelling together, as a two-finger scroll.
const twoFingerDrag = (window: Page, at: Pt) =>
  touches(window, async (s) => {
    const pts = (dy: number) => [
      { x: at.x - 20, y: at.y + dy },
      { x: at.x + 20, y: at.y + dy },
    ];
    await s.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: pts(0) });
    for (let i = 1; i <= 10; i++) await s.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: pts(-6 * i) });
    await s.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
  });

const gestures: [string, (window: Page, at: Pt) => Promise<void>][] = [
  ['a pinch out', (w, at) => pinch(w, at, 20, 80)],
  ['a pinch in', (w, at) => pinch(w, at, 80, 20)],
  ['a double tap', doubleTap],
  ['a two-finger drag', twoFingerDrag],
];

const middle = (window: Page, sel: string) => async (): Promise<Pt> => {
  const b = (await window.locator(sel).first().boundingBox())!;
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
};

// Every finger gesture on every surface leaves the page where it was. place
// brings the surface on screen, again if a gesture took it down, and answers
// the point to press. The fingers are CDP's, so Chromium's alone.
test('phone: no finger gesture zooms or scrolls the page, on any surface', async ({ gw, window, browserName }) => {
  test.skip(browserName !== 'chromium', 'multi-touch is injected over CDP');
  test.setTimeout(300_000);
  await expectStill(window, 'boot');
  await gw.enterSource('home');
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy)];
  const ascend = async () => {
    while ((await gw.focused()).textFocus !== '') await gw.ascendViaCrumb();
    await gw.waitIdle();
  };

  const on = async (what: string, place: () => Promise<Pt>) => {
    for (const [name, run] of gestures) {
      const at = await place();
      await run(window, at);
      await gw.waitIdle();
      await expectStill(window, `${name} on ${what}`);
    }
  };

  // The grid: a pinch is the pane's zoom, both ways.
  const grid = async () => (await ascend(), { x: f.x + f.w / 2, y: f.y + f.h * 0.25 });
  let at = await grid();
  const z0 = (await gw.focused()).zoom;
  await pinch(window, at, 20, 80);
  await gw.waitIdle();
  const z1 = (await gw.focused()).zoom;
  expect(z1, 'a pinch out over the grid zoomed the pane in').toBeGreaterThan(z0);
  await pinch(window, at, 80, 20);
  await gw.waitIdle();
  expect((await gw.focused()).zoom, 'a pinch in over the grid zoomed the pane out').toBeLessThan(z1);
  await on('the grid', grid);

  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  await on('a tile', async () => (await ascend(), gw.cellCenter(f.id, cx, cy)));

  await on('the bar', async () => {
    await ascend();
    const b = await gw.barName();
    return { x: b.x + b.w / 2, y: b.top + b.height / 2 };
  });

  await on('the + menu', async () => {
    await ascend();
    if (!(await gw.menu()).open) await gw.openMenu();
    const m = await gw.menu();
    return { x: m.toggle.x + m.toggle.w / 2, y: m.toggle.y + m.toggle.h / 2 };
  });
  await window.keyboard.press('Escape');

  const circleMenu = async () => {
    if ((await window.locator('#gw-circle-menu').count()) === 0) {
      await longPress(window, await gw.circleCenter());
      await window.locator('#gw-circle-menu').waitFor({ timeout: 5_000 });
      await gw.waitIdle();
    }
  };
  await on('the circle menu', async () => (await ascend(), await circleMenu(), middle(window, '#gw-circle-menu [data-gw-choice="dark"]')()));
  if ((await window.locator('#gw-circle-menu').count()) > 0) await window.keyboard.press('Escape');

  const notices = async () => (await window.evaluate(() => (window as any).__gridwellTest.errors())).notices ?? [];
  await on('a notice', async () => {
    await ascend();
    if ((await notices()).length === 0) {
      await circleMenu();
      await window.locator('#gw-circle-menu [data-gw-choice="dump"]').click();
      await expect.poll(async () => (await notices()).length, { timeout: 20_000 }).toBeGreaterThan(0);
    }
    const e = await window.evaluate(() => (window as any).__gridwellTest.errors());
    return { x: phone.width / 2, y: e.noticesTop + e.noticesH / 2 };
  });

  const rawText = async () => {
    if ((await gw.focused()).textFocus === '') await gw.descendCell(cx, cy);
    if ((await gw.focused()).textMode !== 'text') await gw.toggleTextMode();
    await expect.poll(async () => (await gw.focused()).textMode).toBe('text');
    return middle(window, '#gw-text-editor')();
  };
  await on('a raw text', rawText);
  await on('a rendered text', async () => {
    await rawText();
    await gw.toggleTextMode();
    await expect.poll(async () => (await gw.focused()).textMode).toBe('rendered');
    return middle(window, '#gw-rendered-view')();
  });
  // A pinch whose fingers land one on a DOM overlay and one on the canvas.
  const text = await middle(window, '#gw-rendered-view')();
  const bar = await gw.bar();
  await touches(window, async (s) => {
    const pts = (d: number) => [
      { x: text.x, y: text.y - d },
      { x: text.x, y: bar.top + bar.height / 2 },
    ];
    await s.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: pts(0) });
    for (let i = 1; i <= 10; i++) await s.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: pts(8 * i) });
    await s.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
  });
  await gw.waitIdle();
  await expectStill(window, 'a pinch from a rendered text to the bar');
  await ascend();

  await gw.openMenu();
  await gw.dragCreate('url', cx + 1, cy);
  await on('the entry modal', async () => {
    if ((await window.locator('#gw-url-modal.open').count()) === 0) {
      await ascend();
      await gw.descendCell(cx + 1, cy);
      await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
    }
    return middle(window, '#gw-url-form')();
  });
  if ((await window.locator('#gw-url-modal.open').count()) > 0) await window.click('#gw-url-cancel');
  await ascend();

  await gw.openMenu();
  await gw.dragCreate('shell', cx + 2, cy);
  await on('a live shell', async () => {
    if ((await gw.focused()).textFocus === '') {
      await gw.descendCell(cx + 2, cy);
      await gw.shellAttached();
    }
    return middle(window, '.gw-shell-host')();
  });
  await ascend();
  await gw.deleteTileCell(cx + 2, cy);
});

// iOS Safari zooms the page onto a field it focuses whose font is under 16
// CSS px, and does not zoom back. Chromium does not, so this holds the rule
// rather than the zoom: every surface the keyboard's owner can be in the
// browser (gesture.Keyboard's input, raw editor and terminal; a live page is
// the desktop's) is focused by its own gesture, and the element holding the
// keyboard has a font of at least 16 px. Dismissing each leaves the page
// still, and so does a keyboard-sized shrink of the viewport while it is up.
test('phone: every typing surface has a font iOS does not zoom to, and leaves the page still', async ({
  gw,
  window,
  browserName,
}) => {
  test.setTimeout(240_000);
  await gw.enterSource('home');
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy)];
  const seen = new Set<string>();
  const typing = async (what: string, owner: string) => {
    await expect
      .poll(async () => {
        const k = await window.evaluate(() => (window as any).__gridwellTest.keyboard());
        return [k.owner, k.holds];
      }, { message: `${what} holds the keyboard` })
      .toEqual([owner, true]);
    seen.add(owner);
    const px = await window.evaluate(() => parseFloat(getComputedStyle(document.activeElement!).fontSize));
    expect.soft(px, `${what}: the focused element's font`).toBeGreaterThanOrEqual(16);
    // The on-screen keyboard takes the bottom of the screen and gives it
    // back, by CDP's metrics.
    if (browserName === 'chromium') await touches(window, async (s) => {
      await s.send('Emulation.setDeviceMetricsOverride', { ...phone, height: phone.height - 300, deviceScaleFactor: 3, mobile: true });
      await window.waitForTimeout(150);
      await s.send('Emulation.setDeviceMetricsOverride', { ...phone, deviceScaleFactor: 3, mobile: true });
    });
    await expectStill(window, `${what} with the keyboard up and down`);
  };

  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  await gw.descendCell(cx, cy);
  await expect.poll(async () => (await gw.focused()).textMode).toBe('text');
  await window.touchscreen.tap(...(Object.values(await middle(window, '#gw-text-editor')()) as [number, number]));
  await typing('a raw text', 'editor');
  // Drawn at the canvas's size, over the box the painter lays the text in.
  type Box = { x: number; y: number; w: number; h: number };
  const [box, drawn] = await window.evaluate((): [Box, Box] => {
    const r = document.getElementById('gw-text-editor')!.getBoundingClientRect();
    return [(window as any).__gridwellTest.textInnerBox() as Box, { x: r.x, y: r.y, w: r.width, h: r.height }];
  });
  for (const k of ['x', 'y', 'w', 'h'] as const) expect(Math.abs(drawn[k] - box[k]), `the editor's ${k}`).toBeLessThan(0.5);
  await gw.ascendViaCrumb();
  await expectStill(window, 'a raw text left');

  await gw.openMenu();
  await gw.dragCreate('url', cx + 1, cy);
  await gw.descendCell(cx + 1, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await typing('the entry modal', 'input');
  await window.click('#gw-url-cancel');
  await expect(window.locator('#gw-url-modal.open')).toHaveCount(0);
  await gw.waitIdle();
  await expectStill(window, 'the entry modal closed');
  if ((await gw.focused()).textFocus !== '') await gw.ascendViaCrumb();

  await gw.openMenu();
  await gw.dragCreate('shell', cx + 2, cy);
  await gw.descendCell(cx + 2, cy);
  await gw.shellAttached();
  await typing('a live shell', 'terminal');
  // The shell's name in the bar, renamed.
  await gw.clickBarName('right');
  await window.locator('#gw-rename-input').waitFor({ timeout: 5_000 });
  await typing('the rename input', 'input');
  await window.keyboard.press('Escape');
  await expect(window.locator('#gw-rename-input')).toHaveCount(0);
  await expectStill(window, 'the rename input closed');
  await gw.ascendViaCrumb();
  await expectStill(window, 'a live shell left');
  await gw.deleteTileCell(cx + 2, cy);

  expect([...seen].sort(), 'every typing owner the browser has was focused').toEqual(['editor', 'input', 'terminal']);
});

// Safari scrolls the page to bring a focused field above the keyboard, past
// the end of a page that has no more to show, and can leave it scrolled when
// the field goes. Chromium gives no keyboard, so the page here is given the
// length Safari gives it (a spacer below the canvas) and scrolled as Safari
// scrolls it: with no field, and while a field holds the keyboard.
test('phone: a scroll the browser makes is undone once no field holds the keyboard', async ({ gw, window }) => {
  await gw.enterSource('home');
  const scroll = () =>
    window.evaluate(() => {
      const spacer = document.createElement('div');
      spacer.id = 'safari-length';
      spacer.style.height = '2000px';
      document.body.appendChild(spacer);
      globalThis.scrollTo(0, 300);
    });
  const unscroll = () => window.evaluate(() => document.getElementById('safari-length')?.remove());

  await scroll();
  await expectStill(window, 'a scroll with no field');
  await unscroll();

  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy)];
  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await scroll();
  await window.click('#gw-url-cancel');
  await gw.waitIdle();
  await expectStill(window, 'a scroll while the entry modal was open, closed');
  await unscroll();
});
