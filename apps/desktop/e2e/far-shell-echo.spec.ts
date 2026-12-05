import * as path from 'node:path';
import type { Page } from '@playwright/test';
import { test, expect, homePassword, loginToken } from './fixtures';
import { dumpNow } from './trace';
import { clientStats } from './tracebudget';
import type { GridwellDriver } from './driver';
import { echoOf } from './localecho';

// Typing into a far node's shell, over a direct hop and over one delayed
// each way (fixtures' delayRelay). Every key is timed from its keydown to the
// first animation frame on which its character, or for a space the cursor
// past it, is on screen, from the local echo's guess (shellconn.LocalEcho)
// or from the terminal. Over a delayed hop a key paints within BOUND_MS of
// the direct run's median unless it was typed before its line's first key
// was echoed, the one wait the password rule decides: a new epoch shows
// nothing until the node echoes one of its keys. The same holds after a
// click into the terminal and while another pane mirrors the shell. A key
// once painted never goes blank again, and a guess inks exactly the pixels
// the node's echo of it does, at two font sizes and two pixel densities, and
// with subpixel text, as the CI runner's fontconfig draws it.

const LINES = ['echo one two three', 'ls -d /tmp /usr', 'echo four five six'];
const BOUND_MS = 50;

type Key = { ch: string; at: number; ms: number; from: string; blank: number };
type Line = { keys: Key[]; enterMs: number; stats: any };

const hook = (win: Page, name: string, ...args: unknown[]): Promise<any> =>
  win.evaluate(([n, a]) => (window as any).__gridwellTest[n as string](...(a as unknown[])), [name, args] as [string, unknown[]]);

async function openFarShell(gw: GridwellDriver): Promise<void> {
  await gw.enterSource('second');
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy)];
  await gw.openMenu();
  await gw.dragCreate('shell', cx, cy);
  await gw.descendCell(cx, cy);
  await expect.poll(async () => (await gw.focused()).textFocus, { timeout: 20_000 }).not.toBe('');
  await gw.shellAttached();
}

// typeLine types line at gapMs a key and answers each key's time to paint,
// the frames it was blank again after, and Enter's time to the cursor
// leaving the row.
async function typeLine(win: Page, line: string, gapMs: number): Promise<Line> {
  const before = await echoOf(win);
  await win.evaluate((text) => {
    const w = window as any;
    const h = w.__gridwellTest;
    const b = h.shellBuffer();
    const L = b.baseY + b.cursorY;
    const C = b.cursorX;
    const s = { t: [] as number[], ms: [] as number[], from: [] as string[], blank: [] as number[], enterT: 0, enterMs: -1, done: false };
    w.__echoKeys = s;
    const down = (ev: KeyboardEvent) => {
      if (ev.key === 'Enter') s.enterT = performance.now();
      else if (ev.key.length === 1) s.t.push(performance.now());
    };
    window.addEventListener('keydown', down, { capture: true });
    const start = performance.now();
    const shown = (r: any, i: number) => {
      const col = C + i;
      return r.text[col] === text[i] && (r.from[col] === 'g' || r.cursorLine !== L || r.cursorX > col);
    };
    const tick = () => {
      const now = performance.now();
      const r = h.shellRow(L);
      if (r) {
        for (let i = 0; i < s.ms.length; i++) if (!shown(r, i)) s.blank[i]++;
        while (s.ms.length < s.t.length && shown(r, s.ms.length)) {
          const col = C + s.ms.length;
          s.ms.push(now - s.t[s.ms.length]);
          s.from.push(r.from[col] === 'g' ? 'guess' : 'echo');
          s.blank.push(0);
        }
        if (s.enterT > 0 && s.enterMs < 0 && r.cursorLine !== L) s.enterMs = now - s.enterT;
      }
      if ((s.enterMs >= 0 && s.ms.length === text.length && now - s.enterT > 300) || now - start > 20_000) {
        s.done = true;
        window.removeEventListener('keydown', down, { capture: true });
        return;
      }
      requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  }, line);
  await win.keyboard.type(line, { delay: gapMs });
  await expect.poll(() => win.evaluate(() => (window as any).__echoKeys.ms.length), { timeout: 10_000 }).toBe(line.length);
  await win.waitForTimeout(gapMs);
  await win.keyboard.press('Enter');
  await expect.poll(() => win.evaluate(() => (window as any).__echoKeys.done), { timeout: 20_000 }).toBe(true);
  const s = await win.evaluate(() => (window as any).__echoKeys);
  const after = await echoOf(win);
  const stats: any = { wrong: after.wrong - before.wrong, untyped: after.untyped - before.untyped };
  for (const k of Object.keys(after.keys)) if (after.keys[k] !== before.keys[k]) stats[k] = after.keys[k] - before.keys[k];
  return {
    keys: [...line].map((ch, i) => ({ ch, at: s.t[i] - s.t[0], ms: s.ms[i] ?? Infinity, from: s.from[i] ?? 'never', blank: s.blank[i] ?? 0 })),
    enterMs: Math.round(s.enterMs),
    stats,
  };
}

// session types LINES at a human's rate, then as a burst, a pause between
// lines as a person reads the output.
async function session(win: Page): Promise<{ human: Line[]; burst: Line[] }> {
  const out = { human: [] as Line[], burst: [] as Line[] };
  for (const [kind, gap] of [['human', 125], ['burst', 25]] as const) {
    for (const line of LINES) {
      out[kind].push(await typeLine(win, line, gap));
      await win.waitForTimeout(400);
    }
  }
  return out;
}

const show = (l: Line) =>
  `${l.keys.map((k) => `${k.ch}${Math.round(k.ms)}${k.from === 'guess' ? 'g' : ''}${k.blank ? `!${k.blank}` : ''}`).join(' ')} ⏎${l.enterMs} ${JSON.stringify(l.stats)}`;

const median = (xs: number[]) => [...xs].sort((a, b) => a - b)[Math.floor(xs.length / 2)];

// Box is a cell's ink: its bounds in device px from the cell's top left, and
// its summed difference from the background.
type Box = { x0: number; y0: number; x1: number; y1: number; ink: number };

// inkOf screenshots the cell at col on the cursor's row and the cell below
// it, and measures their ink.
async function inkOf(win: Page, col: number): Promise<Box> {
  const cell = await win.evaluate((c) => {
    const b = (window as any).__gridwellTest.shellBuffer();
    const s = document.querySelector('.xterm-screen')!.getBoundingClientRect();
    const cw = s.width / b.cols;
    const ch = s.height / b.rows;
    return { x: s.left + c * cw, y: s.top + b.cursorY * ch, w: cw, h: 2 * ch };
  }, col);
  const png = await win.screenshot({ clip: { x: cell.x, y: cell.y, width: cell.w, height: cell.h }, scale: 'device' });
  return win.evaluate(async (b64) => {
    const img = new Image();
    img.src = `data:image/png;base64,${b64}`;
    await img.decode();
    const cv = document.createElement('canvas');
    cv.width = img.width;
    cv.height = img.height;
    const g = cv.getContext('2d')!;
    g.drawImage(img, 0, 0);
    const d = g.getImageData(0, 0, img.width, img.height).data;
    const counts = new Map<number, number>();
    for (let i = 0; i < d.length; i += 4) {
      const k = (d[i] << 16) | (d[i + 1] << 8) | d[i + 2];
      counts.set(k, (counts.get(k) ?? 0) + 1);
    }
    const bg = [...counts.entries()].sort((a, b) => b[1] - a[1])[0][0];
    const box = { x0: Infinity, y0: Infinity, x1: -Infinity, y1: -Infinity, ink: 0 };
    for (let y = 0; y < img.height; y++) {
      for (let x = 0; x < img.width; x++) {
        const i = (y * img.width + x) * 4;
        const diff = Math.abs(d[i] - (bg >> 16)) + Math.abs(d[i + 1] - ((bg >> 8) & 255)) + Math.abs(d[i + 2] - (bg & 255));
        if (diff < 48) continue;
        box.ink += diff;
        box.x0 = Math.min(box.x0, x);
        box.y0 = Math.min(box.y0, y);
        box.x1 = Math.max(box.x1, x);
        box.y1 = Math.max(box.y1, y);
      }
    }
    return box;
  }, png.toString('base64'));
}

const frames = (win: Page) => win.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));

// guessAndEcho types ch with the shell's output held and measures its
// guess, then releases the output and measures the node's echo of it.
async function guessAndEcho(win: Page, ch: string): Promise<{ guess: Box; echo: Box }> {
  const col = (await hook(win, 'shellBuffer')).cursorX;
  await hook(win, 'holdShellOutput');
  await win.keyboard.type(ch);
  await expect.poll(async () => (await echoOf(win)).drawn).toBe(ch);
  await frames(win);
  const guess = await inkOf(win, col);
  await hook(win, 'releaseShellOutput');
  await expect.poll(async () => (await echoOf(win)).pending).toBe(0);
  await expect.poll(async () => (await echoOf(win)).drawn).toBe('');
  await frames(win);
  return { guess, echo: await inkOf(win, col) };
}

// sameInk types a few characters on a cleared screen, so nothing but the
// prompt is near the row, and holds each guess to its echo.
async function sameInk(win: Page, label: string): Promise<void> {
  expect((await hook(win, 'shellBuffer')).renderer, 'the guess is drawn as the WebGL renderer draws').toBe('webgl');
  await win.keyboard.press('Control+L');
  await win.waitForTimeout(500);
  await win.keyboard.type('echo ');
  await expect.poll(async () => (await echoOf(win)).pending).toBe(0);
  for (const ch of 'Wgy_') {
    const { guess, echo } = await guessAndEcho(win, ch);
    console.log(`[far-shell-echo] ${label} ${ch} guess ${JSON.stringify(guess)} echo ${JSON.stringify(echo)}`);
    for (const k of ['x0', 'y0', 'x1', 'y1'] as const)
      expect.soft(Math.abs(guess[k] - echo[k]), `${label}: ${ch}'s guess ${k} ${guess[k]} against its echo's ${echo[k]}`).toBeLessThanOrEqual(1);
    expect.soft(Math.abs(guess.ink - echo.ink) / echo.ink, `${label}: ${ch}'s guess inks as its echo does`).toBeLessThan(0.1);
  }
  await win.keyboard.press('Control+U');
  await win.keyboard.press('Enter');
  await win.waitForTimeout(500);
}

let direct = 0;

// held fails a line whose key went blank once drawn, or, over a delayed hop,
// whose key typed after its epoch was confirmed (its line's first key on
// screen) painted BOUND_MS or more past the direct run's median.
function held(l: Line, delay: number, label: string): void {
  console.log(`[far-shell-echo] delay ${delay} ${label} ${show(l)}`);
  const confirmed = l.keys[0].ms;
  for (const [i, k] of l.keys.entries()) {
    expect.soft(k.blank, `${label}: key ${i} (${k.ch}) went blank after it was drawn`).toBe(0);
    if (delay === 0 || k.at < confirmed) continue;
    expect.soft(k.ms, `${label}: key ${i} (${k.ch}), typed ${Math.round(k.at - confirmed)} ms after its epoch was confirmed, against the direct run's ${Math.round(direct)} ms`).toBeLessThan(direct + BOUND_MS);
  }
}

for (const delay of [0, 100, 15, 8]) {
  test.describe(`@far typing in a far shell, ${delay} ms each way`, () => {
    test.use({ extraNodes: ['second'], farDelayMs: delay });

    test(`keys paint, ${delay} ms each way`, async ({ gw, home, window }) => {
      test.setTimeout(180_000);
      await openFarShell(gw);
      const s = await session(window);
      console.log(`[far-shell-echo] delay ${delay} echo ${JSON.stringify(await echoOf(window))}`);
      if (delay === 0) direct = median([...s.human, ...s.burst].flatMap((l) => l.keys.map((k) => k.ms)));
      for (const kind of ['human', 'burst'] as const) for (const l of s[kind]) held(l, delay, kind);
      if (delay === 100) {
        // A click into the terminal, as a person focuses it, then a line.
        const sc = await window.evaluate(() => {
          const r = document.querySelector('.xterm-screen')!.getBoundingClientRect();
          return { x: r.left + r.width / 2, y: r.top + r.height * 0.8 };
        });
        await window.mouse.click(sc.x, sc.y);
        await window.waitForTimeout(300);
        held(await typeLine(window, LINES[0], 125), delay, 'after a click');
        await window.waitForTimeout(400);
        // Another pane showing the shell's grid, so its preview is mirrored.
        const shellPane = (await gw.focused()).id;
        await gw.splitFocusedPaneVertical();
        await gw.waitIdle();
        const sp = (await gw.panes()).find((p) => p.id === shellPane)!;
        await window.mouse.click(sp.x + sp.w / 2, sp.y + sp.h * 0.8);
        await window.waitForTimeout(300);
        await window.evaluate(() => {
          const w = window as any;
          w.__long = [];
          new PerformanceObserver((l) => { for (const e of l.getEntries()) w.__long.push(Math.round(e.duration)); }).observe({ type: 'longtask' });
        });
        const m0 = await hook(window, 'shellMirrors');
        const ml = await typeLine(window, LINES[0], 125);
        const m1 = await hook(window, 'shellMirrors');
        held(ml, delay, 'mirrored');
        expect.soft(m1 - m0, 'the shell was mirrored while typed into').toBeGreaterThan(0);
        // What the mirror's encodes cost the page, from its stats record, reported.
        const st = clientStats((await dumpNow(window, gw.origin, await loginToken(gw.origin, homePassword(home)))).lines);
        const encodes = Object.fromEntries(['frames', 'ms', 'max_ms', 'bytes'].map((k) => [k, st?.[`shell_mirror_${k}`]]));
        console.log(`[far-shell-echo] mirrored ${m1 - m0} times, long tasks ${JSON.stringify(await window.evaluate(() => (window as any).__long))}, encodes ${JSON.stringify(encodes)}`);
        await window.waitForTimeout(400);
        await sameInk(window, 'scale 1');
        for (let i = 0; i < 3; i++) await window.keyboard.press('Control+=');
        await window.waitForTimeout(500);
        await sameInk(window, 'scale 1, zoomed');
      }
    });
  });
}

test.describe('@far typing in a far shell at a scale of 1.5', () => {
  test.use({ extraNodes: ['second'], farDelayMs: 100, forceDeviceScaleFactor: 1.5 });
  test('a guess lands where its echo does', async ({ gw, window }) => {
    test.setTimeout(120_000);
    await openFarShell(gw);
    await typeLine(window, 'echo warm', 125);
    await sameInk(window, 'scale 1.5');
  });
});

test.describe('@far typing in a far shell with subpixel text', () => {
  test.use({ extraNodes: ['second'], farDelayMs: 100, fontconfig: path.join(__dirname, 'lcd-text.conf') });
  test('a guess inks as its echo does', async ({ gw, window }) => {
    test.setTimeout(120_000);
    await openFarShell(gw);
    await typeLine(window, 'echo warm', 125);
    await sameInk(window, 'subpixel');
    for (let i = 0; i < 3; i++) await window.keyboard.press('Control+=');
    await window.waitForTimeout(500);
    await sameInk(window, 'subpixel, zoomed');
  });
});
