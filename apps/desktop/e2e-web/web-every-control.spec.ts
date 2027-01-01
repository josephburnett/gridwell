import * as fs from 'node:fs';
import * as path from 'node:path';
import type { Locator, Page } from '@playwright/test';
import { test, expect, Served } from './fixtures';
import { GridwellDriver } from '../e2e/driver';
import { makeRunDir } from '../e2e/homes';
import { tileAt } from '../e2e/oracle';
import { longPress } from './touch';
import { homePassword } from '../e2e/fixtures';
import { Agent, AgentRefusal, Hand, holding } from '../e2e/agent';

// Every control in test/boundary/controls.txt, pressed with a finger at a
// phone's size, with a mouse at a desktop's, and by an agent holding the
// screen (its press through the MCP API, the page dispatching it): each row is
// brought on screen, pressed, and held to what the row says a press does, and
// the client must still be running after (Joe, 2026-11-22: "Instead we should
// have tests for these cases"). The cases are keyed by row name;
// TestEveryControlIsARow fails a row with no case, and this file fails a case
// with no row. A row whose agent differs runs its case's agent arm.

type Device = 'finger' | 'mouse' | 'agent';
interface Pt {
  x: number;
  y: number;
}

interface Row {
  name: string;
  press: string;
  devices: string;
}

const TABLE = path.resolve(__dirname, '..', '..', '..', 'test', 'boundary', 'controls.txt');

function controls(): Row[] {
  return fs
    .readFileSync(TABLE, 'utf8')
    .split('\n')
    .filter((l) => l.trim() !== '' && !l.startsWith('#'))
    .map((l) => l.split(' | '))
    .map(([name, , press, devices]) => ({ name, press, devices }))
    .filter((r) => !r.devices.startsWith('not a control'));
}

const VIEWPORT: Record<Device, { width: number; height: number }> = {
  finger: { width: 390, height: 844 },
  mouse: { width: 1024, height: 768 },
  agent: { width: 1024, height: 768 },
};

interface Ctx {
  gw: GridwellDriver;
  window: Page;
  serve: Served;
  device: Device;
  // hand is the agent holding the screen, for an agent's press.
  hand?: Hand;
  // The device's plain press: a finger's tap, a mouse's left click.
  press(at: Pt): Promise<void>;
  // pressOnly is press, waiting for nothing after it.
  pressOnly(at: Pt): Promise<void>;
  // The device's right press: a finger's long-press, a mouse's right click.
  pressRight(at: Pt): Promise<void>;
  // press at the middle of what el covers on screen.
  pressOn(el: Locator): Promise<void>;
}

interface Case {
  use?: { filesRoots?: { root: string; label: string }[]; extraYaml?: string };
  run(c: Ctx): Promise<void>;
  // agent is the case for an agent's press where the row says it differs, and
  // mouse a mouse's, on a page whose pointer is not coarse.
  agent?(c: Ctx): Promise<void>;
  mouse?(c: Ctx): Promise<void>;
}

const FILES = makeRunDir();
fs.writeFileSync(path.join(FILES, 'main.go'), 'package main\n');
fs.writeFileSync(path.join(FILES, 'firmware.bin'), Buffer.alloc(300, 0x41));
const filesRoots = [{ root: FILES, label: 'code' }];

const notices = async (window: Page): Promise<any[]> =>
  (await window.evaluate(() => (window as any).__gridwellTest.errors())).notices ?? [];
const keyboard = (window: Page): Promise<{ owner: string; pane: string; active: string }> =>
  window.evaluate(() => (window as any).__gridwellTest.keyboard());
const shown = (window: Page, id: string): Promise<boolean> =>
  window.evaluate((id) => {
    const el = document.getElementById(id) as HTMLElement | null;
    return !!el && el.offsetParent !== null;
  }, id);
const center = async (el: Locator): Promise<Pt> => {
  await el.waitFor({ state: 'visible', timeout: 10_000 });
  const b = (await el.boundingBox())!;
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
};

// An agent's take of this screen, its popup on screen: the call, settled
// with the lease or the refusal.
async function askedToTake(c: Ctx): Promise<{ agent: Agent; session: string; take: Promise<string> }> {
  const agent = new Agent(c.serve.origin, homePassword(c.serve.home));
  const session = await agent.session();
  const take = agent.call('take', { session, name: 'Claude' }).then(
    (out) => out.lease as string,
    (err) => `refused: ${err.message}`,
  );
  await c.window.locator('#gw-control-ask').waitFor({ timeout: 10_000 });
  return { agent, session, take };
}

// A text tile made on home's root at the focused pane's center and descended
// into raw, holding body.
async function newText(c: Ctx, body: string): Promise<{ id: string; gridID: string; cx: number; cy: number }> {
  const { gw } = c;
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const t = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
  await gw.descendCell(cx, cy);
  await expect.poll(async () => (await gw.focused()).textMode).toBe('text');
  if (body !== '') {
    await gw.pasteText(body);
    await expect.poll(() => gw.getTileContent(t.id), { timeout: 10_000 }).toBe(body);
  }
  return { id: t.id, gridID: f.gridID, cx, cy };
}

async function rendered(c: Ctx, body: string) {
  const t = await newText(c, body);
  await c.gw.toggleTextMode();
  await expect.poll(async () => (await c.gw.focused()).textMode).toBe('rendered');
  return t;
}

// A file of the files root, descended into.
async function openFile(c: Ctx, name: string): Promise<void> {
  const { gw } = c;
  await gw.enterSource('code (files)');
  const f = await gw.focused();
  const t = ((await gw.getGrid(f.gridID)).tiles ?? []).find((t) => t.altText === name)!;
  await gw.descendCell(Number(t.x ?? 0), Number(t.y ?? 0));
  await expect.poll(async () => (await gw.focused()).textFocus).not.toBe('');
}

// A url tile dropped on home's root at the focused pane's center plus dx, and
// descended into, which asks for its address in the entry modal.
async function urlAsking(c: Ctx, dx = 0): Promise<{ gridID: string; cx: number; cy: number }> {
  const { gw, window } = c;
  if (dx === 0) await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx) + dx;
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  return { gridID: f.gridID, cx, cy };
}

const urlOf = async (c: Ctx, u: { gridID: string; cx: number; cy: number }) =>
  tileAt(await c.gw.getGrid(u.gridID), 'url', u.cx, u.cy)?.urlString ?? '';

// A door on home's root, descended into, so the bar's name is the door's.
async function doorDescent(c: Ctx): Promise<{ gridID: string; cx: number; cy: number }> {
  const { gw } = c;
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('door', cx, cy);
  await gw.descendCell(cx, cy);
  await expect.poll(async () => (await gw.barName()).editable).toBe(true);
  return { gridID: f.gridID, cx, cy };
}

// A shell on home's root, descended into and attached.
async function liveShell(c: Ctx): Promise<() => Promise<void>> {
  const { gw } = c;
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('shell', cx, cy);
  await gw.descendCell(cx, cy);
  await gw.shellAttached();
  // The tile goes, so its tmux dies before teardown.
  return async () => {
    await gw.ascendViaCrumb();
    await expect.poll(async () => (await gw.focused()).textFocus).toBe('');
    await gw.deleteTileCell(cx, cy);
  };
}

const keyPad = (c: Ctx) => c.window.locator('#gw-key-pad');
async function keysButton(c: Ctx): Promise<Pt> {
  await expect.poll(async () => (await c.gw.bar()).beside?.kind).toBe('keys');
  const b = (await c.gw.bar()).beside!;
  return { x: b.x, y: b.y };
}
async function noKeysButton(c: Ctx): Promise<void> {
  const done = await liveShell(c);
  expect(await c.gw.barSlot()).toBe('freeze');
  expect((await c.gw.bar()).beside, 'just on phones').toBeUndefined();
  await done();
}

async function openRename(c: Ctx): Promise<Locator> {
  const b = await c.gw.barName();
  await c.pressRight({ x: b.x + b.w / 2, y: b.top + b.height / 2 });
  const input = c.window.locator('#gw-rename-input');
  await expect(input).toBeVisible();
  return input;
}

async function openCircleMenu(c: Ctx): Promise<Locator> {
  await c.gw.enterSource('home');
  await c.pressRight(await c.gw.circleCenter());
  const popover = c.window.locator('#gw-circle-menu');
  await popover.waitFor({ timeout: 5_000 });
  return popover;
}

// The middle of the focused pane, the grid's background on a fresh grid.
async function paneMiddle(c: Ctx): Promise<Pt> {
  const f = await c.gw.focused();
  return { x: f.x + f.w / 2, y: f.y + f.h / 3 };
}

// noAgentAnswers is an agent's press on the popup's button sel: the screen
// is asked, not taken, so the node refuses the press as not handed, and the
// page's own dispatch of a press there, which is how the agent's press would
// reach it, answers nothing either; the user's Deny then ends the ask.
async function noAgentAnswers(c: Ctx, sel: string): Promise<void> {
  const { agent, session, take } = await askedToTake(c);
  const at = await center(c.window.locator(sel));
  await expect(agent.call('press', { session, lease: 'none', at: { point: at } })).rejects.toThrow(/not handed/);
  await c.window.evaluate((sel) => {
    const b = document.querySelector(sel)!;
    for (const type of ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'])
      b.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true }));
  }, sel);
  await c.window.waitForTimeout(300);
  await expect(c.window.locator('#gw-control-ask'), 'the page answered no untrusted press').toHaveCount(1);
  const deny = await center(c.window.locator('#gw-control-deny'));
  await c.window.mouse.click(deny.x, deny.y);
  expect(await take).toContain('denied');
}

const cases: Record<string, Case> = {
  '+ circle': {
    async run(c) {
      await c.gw.enterSource('home');
      const m = await c.gw.menu();
      expect(m.open, 'the menu starts closed').toBe(false);
      await c.press({ x: m.plusX, y: m.plusY });
      await expect.poll(async () => (await c.gw.menu()).open).toBe(true);
    },
  },

  'notice row': {
    async run(c) {
      await c.gw.enterSource('home');
      await c.gw.rightClickCircle();
      await c.window.locator('#gw-circle-menu [data-gw-choice="dump"]').click();
      await expect.poll(async () => (await notices(c.window)).length, { timeout: 20_000 }).toBeGreaterThan(0);
      const n = (await notices(c.window))[0];
      expect(n.button, 'the dump notice has no button').toBeFalsy();
      const h = c.window.viewportSize()!.height;
      await c.press({ x: 10, y: h - 5 });
      await expect.poll(async () => (await notices(c.window)).length).toBe(0);
    },
  },

  'notice Reload': {
    async run(c) {
      const { gw, window } = c;
      await gw.enterSource('home');
      let on = true;
      await window.route('**/gridwell.v1.Gridwell/**', async (route) => {
        if (!on) return route.continue();
        await route.continue({ headers: { ...route.request().headers(), 'gridwell-build': 'e2e-old-build' } });
      });
      const f = await gw.focused();
      await gw.panFocusedGrid(Math.round(f.cx) + 1, Math.round(f.cy), Math.round(f.cx) - 1, Math.round(f.cy));
      const build = async () => (await notices(window)).find((n) => n.source === 'build');
      await expect.poll(async () => (await build())?.button, { timeout: 30_000 }).toBeTruthy();
      // The notice stands until the press; the page's calls are its build's
      // again before it, so an agent's take, whose Approve is a call, lands.
      on = false;
      const reloaded = window.waitForEvent('load', { timeout: 60_000 });
      const b = (await build())!.button;
      // The press reloads the page, so nothing waits on the page it leaves.
      await c.pressOnly({ x: b.x + b.w / 2, y: b.y + b.h / 2 });
      await reloaded;
      await window.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
      expect(
        await window.evaluate(() => (performance.getEntriesByType('navigation')[0] as PerformanceNavigationTiming).type),
      ).toBe('reload');
    },
  },

  'notice Disable': {
    use: { extraYaml: 'connections:\n  - name: awaycon\n    label: away\n    addr: 127.0.0.1:1\n' },
    async run(c) {
      const { gw, window } = c;
      await gw.enterSource('home');
      const away = (await gw.sources()).find((p) => p.label === 'away')!;
      const health = async () => (await notices(window)).find((n) => n.source === 'source:' + away.uuid);
      await expect.poll(async () => (await health())?.button, { timeout: 30_000 }).toBeTruthy();
      const b = (await health()).button;
      await c.press({ x: b.x + b.w / 2, y: b.y + b.h / 2 });
      await expect.poll(health, { timeout: 15_000 }).toBeUndefined();
      expect((await notices(window)).filter((n) => n.source === 'rpc:DisableSource'), 'the verb was taken').toEqual([]);
    },
  },

  'text toggle': {
    async run(c) {
      await newText(c, '');
      await expect.poll(() => c.gw.barSlot()).toBe('texttoggle');
      // Where the DOM button stood before the bar drew it: 28 wide, centered
      // 24 from the bar's right end, mid-row.
      const b = await c.gw.bar();
      const m = await c.gw.menu();
      expect([m.plusX, m.plusY], 'the toggle sits where it stood').toEqual([b.left + b.width - 24, b.top + b.height / 2]);
      await c.press({ x: m.plusX, y: m.plusY });
      await expect.poll(async () => (await c.gw.focused()).textMode).toBe('rendered');
      await c.press({ x: m.plusX, y: m.plusY });
      await expect.poll(async () => (await c.gw.focused()).textMode).toBe('text');
    },
  },

  'info toggle': {
    use: { filesRoots },
    async run(c) {
      await openFile(c, 'main.go');
      await expect.poll(() => c.gw.textareaValue(), { timeout: 10_000 }).toBe('package main\n');
      await expect.poll(async () => (await c.gw.bar()).beside).toBeTruthy();
      const b = await c.gw.bar();
      const info = b.beside!;
      // Where the DOM button stood: 35 left of the circle's center, 28 wide.
      expect([info.x, info.y, info.r], 'the i sits where it stood').toEqual([b.left + b.width - 59, b.top + b.height / 2, 14]);
      const btn = { x: info.x, y: info.y };
      await c.press(btn);
      await expect.poll(async () => (await c.gw.focused()).textMode).toBe('info');
      await expect.poll(() => shown(c.window, 'gw-file-info')).toBe(true);
      await c.press(btn);
      await expect.poll(async () => (await c.gw.focused()).textMode).not.toBe('info');
      await expect.poll(() => shown(c.window, 'gw-file-info')).toBe(false);
    },
  },

  'key pad button': {
    async run(c) {
      const done = await liveShell(c);
      const btn = await keysButton(c);
      await c.press(btn);
      await expect(keyPad(c)).toBeVisible();
      await c.press(btn);
      await expect(keyPad(c)).toHaveCount(0);
      await done();
    },
    mouse: noKeysButton,
    async agent(c) {
      const done = await liveShell(c);
      await expect(c.press(await keysButton(c))).rejects.toThrow(/not reachable by an agent/);
      await expect(keyPad(c)).toHaveCount(0);
      expect((await c.hand!.look()).bar.beside.kind, 'look shows the button').toBe('keys');
      await done();
    },
  },

  'key pad key': {
    async run(c) {
      const done = await liveShell(c);
      await c.window.keyboard.type('sleep 1000');
      await c.window.keyboard.press('Enter');
      await c.press(await keysButton(c));
      await c.pressOn(keyPad(c).locator('[data-gw-choice="ctrl-c"]'));
      // A prompt again, so the sleep was interrupted.
      await c.gw.shellAttached();
      await expect(keyPad(c)).toBeVisible();
      expect(await keyboard(c.window)).toMatchObject({ owner: 'terminal', active: 'terminal' });
      await done();
    },
    mouse: noKeysButton,
    async agent(c) {
      const done = await liveShell(c);
      const btn = await keysButton(c);
      await c.window.touchscreen.tap(btn.x, btn.y);
      await expect(keyPad(c)).toBeVisible();
      await expect(c.pressOn(keyPad(c).locator('[data-gw-choice="zoom-in"]'))).rejects.toThrow(/not reachable by an agent/);
      await expect(c.hand!.press({ choice: 'esc' })).rejects.toThrow(/not reachable by an agent/);
      await done();
    },
  },

  'see more': {
    use: { filesRoots },
    async run(c) {
      await openFile(c, 'firmware.bin');
      await expect.poll(() => shown(c.window, 'gw-file-info-table'), { timeout: 10_000 }).toBe(true);
      expect(await shown(c.window, 'gw-file-hex'), 'the hex view waits for see more').toBe(false);
      const more = c.window.locator('#gw-file-see-more');
      await c.pressOn(more);
      await expect.poll(() => shown(c.window, 'gw-file-hex')).toBe(true);
      await c.pressOn(more);
      await expect.poll(() => shown(c.window, 'gw-file-hex')).toBe(false);
    },
  },

  editor: {
    async run(c) {
      await newText(c, 'aaaa\nbbbb');
      const at = await c.window.evaluate(() => {
        const ta = document.getElementById('gw-text-editor') as HTMLTextAreaElement;
        const r = ta.getBoundingClientRect();
        const s = getComputedStyle(ta);
        return {
          caret: ta.selectionStart,
          x: r.left + parseFloat(s.paddingLeft) + 2,
          y: r.top + parseFloat(s.paddingTop) + parseFloat(s.lineHeight) / 2,
        };
      });
      expect(at.caret, 'the paste left the caret at the end').toBe(9);
      await c.press(at);
      await expect
        .poll(() => c.window.evaluate(() => (document.getElementById('gw-text-editor') as HTMLTextAreaElement).selectionStart))
        .toBeLessThanOrEqual(1);
      expect(await keyboard(c.window)).toMatchObject({ owner: 'editor', active: 'textarea' });
    },
  },

  'task checkbox': {
    async run(c) {
      const t = await rendered(c, '- [ ] a');
      await c.pressOn(c.window.locator('#gw-rendered-view input[type=checkbox]'));
      await expect.poll(() => c.gw.getTileContent(t.id), { timeout: 10_000 }).toBe('- [x] a');
    },
  },

  'rendered link': {
    async run(c) {
      await rendered(c, '[away](https://example.com/)');
      const before = (await c.gw.panes()).length;
      await c.pressOn(c.window.locator('#gw-rendered-view a'));
      await expect.poll(async () => (await c.gw.panes()).length, { timeout: 10_000 }).toBe(before + 1);
    },
  },

  'preview link': {
    async run(c) {
      const t = await rendered(c, '[away](https://example.com/)');
      await c.gw.ascendViaCrumb();
      const grid = await c.gw.focused();
      expect(grid.textFocus).toBe('');
      const links = (): Promise<{ x: number; y: number; w: number; h: number }[]> =>
        c.window.evaluate(
          ([p, id]) => (window as any).__gridwellTest.renderedLinks(p, id) ?? [],
          [grid.id, t.id] as [string, string],
        );
      await expect.poll(async () => (await links()).length, { timeout: 15_000 }).toBeGreaterThan(0);
      const l = (await links())[0];
      await c.press({ x: l.x + l.w / 2, y: l.y + l.h / 2 });
      await expect.poll(async () => (await c.gw.panes()).length, { timeout: 10_000 }).toBe(2);
      const upper = (await c.gw.panes()).find((p) => p.id === grid.id)!;
      expect(upper.textFocus, 'the grid pane did not descend').toBe('');
      expect(upper.gridID).toBe(grid.gridID);
    },
  },

  terminal: {
    async run(c) {
      const { gw, window } = c;
      await gw.enterSource('home');
      await gw.splitFocusedPaneVertical();
      await gw.waitIdle();
      const f = await gw.focused();
      const cx = Math.round(f.cx);
      const cy = Math.round(f.cy);
      await gw.openMenu();
      await gw.dragCreate('shell', cx, cy);
      await gw.descendCell(cx, cy);
      await gw.shellAttached();
      const other = (await gw.panes()).find((p) => p.id !== f.id)!;
      await gw.focusPane(other);
      expect((await gw.focused()).id).toBe(other.id);
      await c.pressOn(window.locator('.gw-shell-host'));
      await expect.poll(async () => (await gw.focused()).id).toBe(f.id);
      await expect.poll(async () => (await keyboard(window)).owner).toBe('terminal');
      // The tile goes, so its tmux dies before teardown.
      await gw.ascendViaCrumb();
      await expect.poll(async () => (await gw.focused()).textFocus).toBe('');
      await gw.deleteTileCell(cx, cy);
    },
  },

  'circle menu row': {
    async run(c) {
      expect(await c.gw.theme()).toBe('dark');
      const popover = await openCircleMenu(c);
      await c.pressOn(popover.locator('[data-gw-choice="light"]'));
      await expect(popover).toHaveCount(0);
      await expect.poll(() => c.gw.theme()).toBe('light');
    },
  },

  'circle menu outside': {
    async run(c) {
      const popover = await openCircleMenu(c);
      await c.press(await paneMiddle(c));
      await expect(popover).toHaveCount(0);
      expect(await c.gw.theme(), 'nothing was picked').toBe('dark');
    },
  },

  'rename input': {
    async run(c) {
      await doorDescent(c);
      const input = await openRename(c);
      await c.pressOn(input);
      await c.window.waitForTimeout(300);
      await expect(input, 'a press on it keeps it open').toBeVisible();
      expect((await keyboard(c.window)).active).toBe('#gw-rename-input');
      await input.press('Escape');
      await expect(input).toHaveCount(0);
    },
  },

  'rename outside': {
    async run(c) {
      const d = await doorDescent(c);
      const input = await openRename(c);
      await input.fill('renamed by a press');
      await c.press(await paneMiddle(c));
      await expect(input).toHaveCount(0);
      await expect
        .poll(async () => tileAt(await c.gw.getGrid(d.gridID), 'door', d.cx, d.cy)?.altText, { timeout: 10_000 })
        .toBe('renamed by a press');
    },
  },

  'entry input': {
    async run(c) {
      await urlAsking(c);
      await c.pressOn(c.window.locator('#gw-url-input'));
      await expect(c.window.locator('#gw-url-modal.open')).toHaveCount(1);
      expect((await keyboard(c.window)).active).toBe('#gw-url-input');
    },
  },

  'take-over approve': {
    async run(c) {
      const { take } = await askedToTake(c);
      await c.pressOn(c.window.locator('#gw-control-approve'));
      expect(await take).toMatch(/^[0-9a-f]{32}$/);
      await expect(c.window.locator('#gw-control-box')).toHaveCount(1);
      await expect(c.window.locator('#gw-control-ask')).toHaveCount(0);
    },
    agent: (c) => noAgentAnswers(c, '#gw-control-approve'),
  },

  'take-over deny': {
    async run(c) {
      const { take } = await askedToTake(c);
      await c.pressOn(c.window.locator('#gw-control-deny'));
      expect(await take).toContain('denied');
      await expect(c.window.locator('#gw-control-ask')).toHaveCount(0);
      await expect(c.window.locator('#gw-control-box')).toHaveCount(0);
    },
    agent: (c) => noAgentAnswers(c, '#gw-control-deny'),
  },

  'take-back label': {
    async run(c) {
      const { agent, session, take } = await askedToTake(c);
      await c.pressOn(c.window.locator('#gw-control-approve'));
      const lease = await take;
      await c.pressOn(c.window.locator('#gw-control-label'));
      await expect(c.window.locator('#gw-control-box')).toHaveCount(0);
      await expect(agent.call('release', { session, lease })).rejects.toThrow(/not handed/);
    },
    // An agent's own press on the label takes nothing back.
    async agent(c) {
      c.hand = await holding(c.window, new Agent(c.serve.origin, homePassword(c.serve.home)));
      await c.pressOn(c.window.locator('#gw-control-label'));
      await expect(c.window.locator('#gw-control-box')).toHaveCount(1);
      const s = await c.hand!.look();
      expect(s.control.state).toBe('taken');
      await c.hand!.release();
      await expect(c.window.locator('#gw-control-box')).toHaveCount(0);
    },
  },

  'entry cancel': {
    async run(c) {
      const u = await urlAsking(c);
      await c.pressOn(c.window.locator('#gw-url-cancel'));
      await expect(c.window.locator('#gw-url-modal.open')).toHaveCount(0);
      expect(await urlOf(c, u), 'nothing was made').toBe('');
    },
  },

  'entry create': {
    async run(c) {
      const u = await urlAsking(c);
      await c.window.fill('#gw-url-input', 'example.com');
      await c.pressOn(c.window.locator('#gw-url-submit'));
      await expect(c.window.locator('#gw-url-modal.open')).toHaveCount(0);
      await expect.poll(() => urlOf(c, u), { timeout: 10_000 }).toContain('example.com');
    },
  },

  'entry backdrop': {
    async run(c) {
      const u = await urlAsking(c);
      const card = (await c.window.locator('#gw-url-form').boundingBox())!;
      await c.press({ x: card.x + card.width / 2, y: Math.max(2, card.y / 2) });
      await expect(c.window.locator('#gw-url-modal.open')).toHaveCount(0);
      expect(await urlOf(c, u), 'nothing was made').toBe('');
    },
  },

  'entry suggestion': {
    async run(c) {
      const first = await urlAsking(c);
      await c.window.fill('#gw-url-input', 'example.com');
      await c.window.locator('#gw-url-form').evaluate((form: HTMLFormElement) => form.requestSubmit());
      await expect.poll(() => urlOf(c, first), { timeout: 10_000 }).toContain('example.com');
      await expect.poll(async () => (await c.gw.focused()).textFocus).not.toBe('');
      await c.gw.waitIdle();
      await c.gw.ascendViaCrumb();
      await expect.poll(async () => (await c.gw.focused()).textFocus).toBe('');
      // A press while the ascent animates lands its focus alone (gesture.PressStartsGesture).
      await expect.poll(() => c.window.evaluate(() => (window as any).__gridwellTest.idleDetail().transition)).toBe(false);
      const second = await urlAsking(c, 1);
      await c.pressOn(c.window.locator('#gw-url-suggest li').first());
      await expect(c.window.locator('#gw-url-modal.open')).toHaveCount(0);
      await expect.poll(() => urlOf(c, second), { timeout: 10_000 }).toContain('example.com');
    },
  },
};

test('every case is a row of the controls table', () => {
  const names = controls().map((r) => r.name);
  expect(Object.keys(cases).filter((k) => !names.includes(k)), 'cases no row names').toEqual([]);
  expect(names.filter((n) => !cases[n]), 'rows with no case').toEqual([]);
});

for (const row of controls()) {
  const k = cases[row.name];
  if (!k) continue;
  test.describe(`control: ${row.name}`, () => {
    if (k.use) test.use(k.use);
    for (const device of ['finger', 'mouse', 'agent'] as Device[]) {
      test.describe(device, () => {
        test.use({ viewport: VIEWPORT[device] });
        if (device === 'mouse' && k.mouse) test.use({ hasTouch: false });
        test(`a ${device} press ${row.press}`, async ({ gw, window, serve }) => {
          const c: Ctx = {
            gw,
            window,
            serve,
            device,
            press: async (at) => {
              await press(at);
              await gw.waitIdle();
            },
            pressOnly: (at) => press(at),
            pressRight: async (at) => {
              if (device === 'finger') await longPress(window, at);
              else if (device === 'agent') await agentPress(at, 'right');
              else await window.mouse.click(at.x, at.y, { button: 'right' });
              await gw.waitIdle();
            },
            pressOn: async (el) => {
              await press(await center(el));
              await gw.waitIdle();
            },
          };
          // An agent's press takes the screen first, the user approving,
          // and again whenever the user's own input took it back.
          const agentPress = async (at: Pt, button = 'left') => {
            if (!c.hand || (await c.hand.look()).control.state !== 'taken') {
              c.hand = await holding(window, new Agent(serve.origin, homePassword(serve.home)));
            }
            await c.hand.press({ point: { x: at.x, y: at.y } }, { button }).catch((e) => {
              // A press that reloads the page ends with the screen.
              if (!(e instanceof AgentRefusal && /went away/.test(e.text))) throw e;
            });
          };
          const press = (at: Pt) =>
            device === 'finger'
              ? window.touchscreen.tap(at.x, at.y)
              : device === 'agent'
                ? agentPress(at)
                : window.mouse.click(at.x, at.y);
          await ((device !== 'finger' && k[device]) || k.run)(c);
          await expect(window.locator('#gw-boot.failed'), 'the client is still running').toHaveCount(0);
          expect((await gw.panes()).length, 'and answers').toBeGreaterThan(0);
        });
      });
    }
  });
}
