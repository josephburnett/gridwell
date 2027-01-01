import type { Page } from '@playwright/test';
import { test, expect } from './fixtures';
import type { GridwellDriver } from '../e2e/driver';
import { tileAt } from '../e2e/oracle';
import { longPress } from './touch';

// The key pad over a live shell on a phone (Joe, 2027-01-01: "just on phones.
// open until i close it. arrows and tab is a good addition. give me zoom in
// and out too"). Its button's absence with a mouse and an agent's refusal are
// web-every-control.spec.ts's.

test.use({ isMobile: true, hasTouch: true, viewport: { width: 390, height: 664 }, deviceScaleFactor: 2 });

const shellText = (window: Page): Promise<string> => window.evaluate(() => (window as any).__gridwellTest.shellText());
const tapKey = (window: Page, id: string) => window.locator(`#gw-key-pad [data-gw-choice="${id}"]`).tap();
const tapButton = async (gw: GridwellDriver, window: Page) => {
  await expect.poll(async () => (await gw.bar()).beside?.kind).toBe('keys');
  const b = (await gw.bar()).beside!;
  await window.touchscreen.tap(b.x, b.y);
};

async function liveShell(gw: GridwellDriver) {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('shell', cx, cy);
  await gw.descendCell(cx, cy);
  await gw.shellAttached();
  return {
    zoom: async () => Number(tileAt(await gw.getGrid(f.gridID), 'shell', cx, cy)?.contentZoom ?? 0),
    ascend: async () => {
      await gw.ascendViaCrumb();
      await expect.poll(async () => (await gw.focused()).textFocus).toBe('');
    },
    done: () => gw.deleteTileCell(cx, cy),
  };
}

test('the pad types its keys, stays open over a usable terminal, and closes by its button', async ({ gw, window }) => {
  const shell = await liveShell(gw);
  // Counts every time the terminal's field loses the focus, which drops a
  // phone's keyboard.
  await window.evaluate(() => {
    (window as any).blurs = 0;
    document.querySelector('.gw-shell-host textarea')!.addEventListener('blur', () => (window as any).blurs++);
  });
  const pad = window.locator('#gw-key-pad');
  await expect(pad).toHaveCount(0);
  await tapButton(gw, window);
  await expect(pad).toBeVisible();

  // Unbuffered, each byte shown as cat names it.
  await window.keyboard.type('stty -icanon -echo; clear; cat -vT');
  await window.keyboard.press('Enter');
  await expect.poll(() => shellText(window)).not.toContain('cat -vT');
  let want = '';
  const sends = async (id: string, seen: string) => {
    await tapKey(window, id);
    want += seen;
    await expect.poll(async () => (await shellText(window)).replace(/\s/g, ''), { message: id }).toBe(want);
  };
  await sends('esc', '^[');
  await sends('tab', '^I');
  await sends('shift-tab', '^[[Z');
  await sends('up', '^[[A');
  await sends('down', '^[[B');
  await sends('right', '^[[C');
  await sends('left', '^[[D');
  await sends('left', '^[[D');

  expect(await window.evaluate(() => (window as any).blurs), "the phone's keyboard was never dropped").toBe(0);

  // A tap on the terminal leaves the pad open, and the terminal takes keys.
  const host = (await window.locator('.gw-shell-host').boundingBox())!;
  await window.touchscreen.tap(host.x + host.width / 2, host.y + 40);
  await window.keyboard.type('xyz');
  want += 'xyz';
  await expect.poll(async () => (await shellText(window)).replace(/\s/g, '')).toBe(want);
  await expect(pad).toBeVisible();

  // An application cursor mode program reads the arrows its own way.
  await tapKey(window, 'ctrl-c');
  await window.keyboard.type("clear; printf '\\033[?1h'; cat -vT");
  await window.keyboard.press('Enter');
  await expect.poll(async () => (await shellText(window)).replace(/\s/g, '')).toBe('');
  want = '';
  await sends('up', '^[OA');
  await sends('left', '^[OD');
  await sends('esc', '^[');
  await tapKey(window, 'ctrl-c');
  await window.keyboard.type("stty sane; printf '\\033[?1l'");
  await window.keyboard.press('Enter');
  await gw.shellAttached();

  const keyboard = await window.evaluate(() => (window as any).__gridwellTest.keyboard());
  expect(keyboard).toMatchObject({ owner: 'terminal', active: 'terminal' });

  await tapButton(gw, window);
  await expect(pad).toHaveCount(0);
  await shell.ascend();
  await shell.done();
});

test('the pad zooms the terminal, each press from the last, and the row keeps it', async ({ gw, window }) => {
  const shell = await liveShell(gw);
  const cols = async () => {
    const mark = `c${Math.random().toString(36).slice(2, 7)}`;
    await window.keyboard.type(`echo ${mark}$(tput cols)_`);
    await window.keyboard.press('Enter');
    const re = new RegExp(`${mark}(\\d+)_`);
    await expect.poll(async () => re.test(await shellText(window))).toBe(true);
    return Number(re.exec(await shellText(window))![1]);
  };
  const before = await cols();
  await tapButton(gw, window);
  await tapKey(window, 'zoom-in');
  await tapKey(window, 'zoom-in');
  await expect.poll(shell.zoom).toBeCloseTo(1.21, 5);
  await expect.poll(cols, { message: 'larger text, fewer columns' }).toBeLessThan(before);
  await tapKey(window, 'zoom-out');
  await expect.poll(shell.zoom).toBeCloseTo(1.1, 5);
  await tapKey(window, 'zoom-out');
  await expect.poll(cols).toBe(before);
  await shell.ascend();
  await shell.done();
});

test('the pad goes with its button: an ascent, a freeze', async ({ gw, window }) => {
  const shell = await liveShell(gw);
  const pad = window.locator('#gw-key-pad');
  await tapButton(gw, window);
  await expect(pad).toBeVisible();
  await shell.ascend();
  await expect(pad).toHaveCount(0);
  expect((await gw.bar()).beside).toBeUndefined();

  const f = await gw.focused();
  await gw.descendCell(Math.round(f.cx), Math.round(f.cy));
  await expect.poll(() => gw.barSlot()).toBe('freeze');
  await expect(pad, 'a new descent starts with it closed').toHaveCount(0);
  await tapButton(gw, window);
  await expect(pad).toBeVisible();
  const c = await gw.circleCenter();
  await window.touchscreen.tap(c.x, c.y);
  await expect.poll(() => gw.barSlot()).toBe('golive');
  await expect(pad).toHaveCount(0);
  expect((await gw.bar()).beside, 'a frozen shell takes no keys').toBeUndefined();
  await shell.ascend();
  await shell.done();
});

test('on a 320 px phone with its keyboard up the pad fits, and the name stops short of the button', async ({ gw, window }) => {
  await window.setViewportSize({ width: 320, height: 300 });
  const shell = await liveShell(gw);
  const name = await gw.barName();
  await longPress(window, { x: name.x + name.w / 2, y: name.top + name.height / 2 });
  const input = window.locator('#gw-rename-input');
  await input.fill('a shell with a name far longer than the bar of a small phone');
  await input.press('Enter');
  await expect.poll(async () => (await gw.barName()).label).toContain('far longer');
  const b = (await gw.bar()).beside!;
  const t = await gw.barName();
  expect(t.x + t.w).toBeLessThanOrEqual(b.x - b.r);

  await tapButton(gw, window);
  const box = (await window.locator('#gw-key-pad').boundingBox())!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(320);
  expect(box.y + box.height).toBeLessThanOrEqual(b.y - b.r);
  // The keyboard goes down: the pad follows its button.
  await window.setViewportSize({ width: 320, height: 568 });
  await expect.poll(async () => (await window.locator('#gw-key-pad').boundingBox())!.y).toBeGreaterThan(box.y + 200);
  await shell.ascend();
  await shell.done();
});
