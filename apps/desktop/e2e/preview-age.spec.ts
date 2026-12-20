import { chromium, type Browser, type ElectronApplication, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import * as fs from 'node:fs';
import * as http from 'node:http';
import * as path from 'node:path';
import { test, expect, homePassword, loginToken } from './fixtures';
import { GridwellDriver } from './driver';
import { Agent } from './agent';
import { makeRunDir } from './homes';
import { getTile, tileAt } from './oracle';
import { dumpNow } from './trace';

// The age of a live tile's preview, read from a dump alone by
// scripts/preview-ages.mjs (Joe, 2026-12-20: "I want you to verify that
// previews are indeed kept up to date. do you have enough metrics in a log
// dump to verify?"). What the code promises today: a live url or shell tile
// writes no preview while it stays live, whatever its page or terminal
// does while no other screen shows it, so its preview ages for as long as it
// is live and unneeded; the ascent that leaves it captures it once, posted,
// and the node writes that capture, so the preview is fresh again from then.
// While another screen shows it (Joe, 2026-12-20, "Only while someone needs
// it"), the screen holding it writes its preview on a change, at most every
// cadence.PreviewNeededMs, and nothing while it is idle; an agent's read asks it
// for one capture. These specs bound milliseconds, so they are timing
// sensitive.

const SCRIPT = path.resolve(__dirname, '../../../scripts/preview-ages.mjs');
const LIVE_MS = 4_000;
// How long a change takes past the floor to reach the other screen: the
// capture, the write, the event and that screen's read of the preview.
const MARGIN_MS = 3_000;
const ROOT = makeRunDir();
test.use({ filesRoots: [{ root: ROOT, label: 'code' }] });

type Report = {
  tile: string;
  kind: string;
  spans: number;
  liveMs: number;
  captures: Record<string, number>;
  writes: number;
  needs: number;
  maxAgeMs: number;
  detail: {
    spans: { from: number; to: number }[];
    captures: { t: number; bytes: number; posted: boolean }[];
    writes: { t: number; bytes: number }[];
    needs: { t: number; state: string }[];
  };
};

// ages dumps the ring, as Dump logs does, and reads it back through the
// script, so the spec asserts what a reader of a real dump gets.
async function ages(window: Page, gw: GridwellDriver, token: string, file: string): Promise<Report[]> {
  const { lines } = await dumpNow(window, gw.origin, token);
  fs.writeFileSync(file, lines.map((l) => JSON.stringify(l)).join('\n'));
  return JSON.parse(execFileSync('node', [SCRIPT, file, '--json'], { encoding: 'utf8' }));
}

async function servePage(): Promise<{ url: string; close: () => void }> {
  const server = http.createServer((_req, res) => {
    res.writeHead(200, { 'Content-Type': 'text/html' });
    res.end('<!doctype html><title>preview age</title><body style="margin:0;background:#c0392b"></body>');
  });
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  return { url: `http://127.0.0.1:${(server.address() as { port: number }).port}/`, close: () => server.close() };
}

const pageEval = (electronApp: ElectronApplication, id: string, js: string) =>
  electronApp.evaluate((_e, [id, js]) => (globalThis as any).__gwRegistry.webContentsFor(id).executeJavaScript(js), [id, js]);

// liveAndLeft asserts the promise on one tile: none written while live,
// one ascent's capture written once it is left.
async function liveAndLeft(window: Page, gw: GridwellDriver, token: string, out: (n: string) => string, kind: string, tile: string) {
  const live = (await ages(window, gw, token, out(`${kind}-live.jsonl`))).find((r) => r.tile === tile);
  expect(live, `the dump shows ${tile} live`).toBeTruthy();
  expect(live!.kind).toBe(kind);
  expect(live!.liveMs).toBeGreaterThanOrEqual(LIVE_MS);
  expect(live!.writes, 'a preview written while the tile is live and unneeded').toBe(0);
  expect(live!.maxAgeMs).toBeGreaterThanOrEqual(LIVE_MS);

  await gw.ascendViaCrumb();
  let left: Report | undefined;
  await expect
    .poll(async () => {
      left = (await ages(window, gw, token, out(`${kind}-left.jsonl`))).find((r) => r.tile === tile);
      return left?.writes ?? 0;
    }, { timeout: 15_000, message: `the node writes ${tile}'s preview once it is left` })
    .toBe(1);
  expect(left!.captures).toEqual({ ascent: 1 });
  const [cap] = left!.detail.captures;
  const [write] = left!.detail.writes;
  expect(cap.posted).toBe(true);
  expect(write.bytes, "the node writes the capture's bytes").toBe(cap.bytes);
  expect(write.t - left!.detail.spans[0].to, 'the preview is written within 5 s of the ascent').toBeLessThan(5_000);
}

test("a live tile's preview ages while it is live and is written when it is left @timing", async ({ electronApp, gw, window, home }, testInfo) => {
  test.setTimeout(120_000);
  const token = await loginToken(gw.origin, homePassword(home));
  const page = await servePage();
  try {
    await gw.enterSource('home');
    const f = await gw.focused();
    const cx = Math.round(f.cx);
    const cy = Math.round(f.cy);

    await gw.openMenu();
    await gw.dragCreate('url', cx, cy);
    await gw.descendCell(cx, cy);
    await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
    await window.fill('#gw-url-input', page.url);
    await window.locator('#gw-url-form').evaluate((el: HTMLFormElement) => el.requestSubmit());
    await expect
      .poll(() => electronApp.evaluate((_e, id) => !!(globalThis as any).__gwRegistry.webContentsFor(id)?.getURL().startsWith('http://127.0.0.1'), f.id), { timeout: 15_000 })
      .toBe(true);
    await gw.waitIdle();
    const url = tileAt(await gw.getGrid(f.gridID), 'url', cx, cy)!.id;
    await window.waitForTimeout(LIVE_MS / 2);
    await pageEval(electronApp, f.id, "document.body.style.background = '#2b39c0'; document.title = 'changed'");
    await window.waitForTimeout(LIVE_MS / 2);
    await liveAndLeft(window, gw, token, (n) => testInfo.outputPath(n), 'url', url);

    await gw.openMenu();
    await gw.dragCreate('shell', cx + 2, cy);
    await gw.descendCell(cx + 2, cy);
    await gw.shellAttached();
    const shell = tileAt(await gw.getGrid(f.gridID), 'shell', cx + 2, cy)!.id;
    await window.waitForTimeout(LIVE_MS / 2);
    await window.keyboard.type("printf '%s\\n' preview-changed");
    await window.keyboard.press('Enter');
    await gw.waitShellLine('preview-changed');
    await window.waitForTimeout(LIVE_MS / 2);
    await liveAndLeft(window, gw, token, (n) => testInfo.outputPath(n), 'shell', shell);
  } finally {
    page.close();
  }
});

// screenB is a second screen on the node: a plain browser, as a phone is,
// on home's root grid, the grid screen A's live tiles sit on.
async function screenB(origin: string, token: string): Promise<{ browser: Browser; page: Page; gw: GridwellDriver }> {
  const browser = await chromium.launch({ executablePath: process.env.GRIDWELL_WEB_CHROMIUM || '/usr/bin/chromium' });
  const ctx = await browser.newContext({ viewport: { width: 1024, height: 768 } });
  await ctx.addCookies([{ name: 'gridwell_auth', value: token, url: origin }]);
  const page = await ctx.newPage();
  await page.goto(origin + '/?e2e=1');
  await page.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
  return { browser, page, gw: new GridwellDriver(page, origin) };
}

// drawnBlob is the preview blob screen B draws tile by, once its bytes are
// in hand; '' before.
const drawnBlob = (b: Page, tile: string): Promise<string> =>
  b.evaluate((id: string) => {
    const p = (window as any).__gridwellTest.previewOf(id);
    return p && p.held && Number(p.blob) > 0 ? String(p.blob) : '';
  }, tile);

// neededWrites is the node's preview writes of tile since its first need
// started, read from a dump.
async function neededWrites(window: Page, gw: GridwellDriver, token: string, file: string, tile: string): Promise<Report> {
  const r = (await ages(window, gw, token, file)).find((x) => x.tile === tile);
  expect(r, `the dump shows ${tile} live`).toBeTruthy();
  return r!;
}

// needed asserts the promise on one live tile screen B shows: the need's
// start writes it, a change reaches B within the floor and a margin, the
// writes keep the floor, an idle surface writes nothing, and once B leaves
// a change writes nothing.
async function needed(o: {
  window: Page;
  gw: GridwellDriver;
  token: string;
  b: { page: Page; gw: GridwellDriver };
  out: (n: string) => string;
  tile: string;
  password: string;
  change: (n: number) => Promise<void>;
}) {
  const { window, gw, token, b, out, tile, change } = o;
  // cadence.PreviewNeededMs, the least time between two needed writes.
  const floor = (await gw.cadences()).previewNeededMs;
  await b.gw.enterSource('home');
  let first = '';
  await expect
    .poll(async () => (first = await drawnBlob(b.page, tile)), { timeout: floor + MARGIN_MS, message: 'the need started a write screen B draws' })
    .not.toBe('');
  // A new blob, drawn: one not yet held reads '', which is no change.
  const drawnOtherThan = async (was: string) => {
    const now = await drawnBlob(b.page, tile);
    return now !== '' && now !== was ? now : '';
  };
  await change(1);
  let second = '';
  await expect
    .poll(async () => (second = await drawnOtherThan(first)), { timeout: floor + MARGIN_MS, message: 'a change reached screen B with no gesture' })
    .not.toBe('');
  await change(2);
  await expect
    .poll(() => drawnOtherThan(second), { timeout: floor + MARGIN_MS, message: 'a second change reached screen B' })
    .not.toBe('');

  // The page's capture records reach the node a batch behind its writes.
  let r!: Report;
  await expect
    .poll(async () => (r = await neededWrites(window, gw, token, out('needed.jsonl'), tile)).captures.needed ?? 0, {
      timeout: 10_000,
      message: 'each write a needed capture',
    })
    .toBeGreaterThanOrEqual(3);
  expect(r.needs, 'the node recorded the need').toBeGreaterThanOrEqual(1);
  const ts = r.detail.writes.map((w) => w.t);
  for (let i = 1; i < ts.length; i++) {
    expect(ts[i] - ts[i - 1], 'two needed writes inside the floor').toBeGreaterThan(floor - 500);
  }

  // Idle: nothing changes, so nothing is written however long it is needed.
  await window.waitForTimeout(floor + 1_000);
  const idle = r.writes;
  r = await neededWrites(window, gw, token, out('idle.jsonl'), tile);
  expect(r.writes, 'an idle surface wrote its preview').toBe(idle);

  // An agent's read of it while needed and unchanged asks the screen, which
  // says its stored preview is what it shows.
  const agent = new Agent(gw.origin, o.password);
  const read = await agent.call('read_tiles', { ids: [tile], preview: true });
  expect(read.tiles[0].preview_from).toContain('unchanged since its preview was written');

  // B leaves for the files: nothing on it shows the tile, so a change writes
  // nothing. A sleep is the only way to see nothing happen.
  await b.gw.enterSource('code (files)');
  await window.waitForTimeout(1_000);
  const left = (await neededWrites(window, gw, token, out('left.jsonl'), tile)).writes;
  await change(3);
  await window.waitForTimeout(floor + MARGIN_MS);
  r = await neededWrites(window, gw, token, out('after.jsonl'), tile);
  expect(r.writes, 'a write once no other screen showed the tile').toBe(left);
  expect(r.detail.needs.at(-1)?.state, "the need's stop is recorded").toBe('stop');

  // An agent's read now asks the screen for a capture, since nothing watches
  // the tile, and answers that screen's picture.
  const before = String(((await getTile(gw.origin, tile)) as any).previewBlobId ?? '');
  const asked = await agent.call('read_tiles', { ids: [tile], preview: true });
  expect(asked.tiles[0].preview_from).toContain('captured as it shows it now');
  expect(String(((await getTile(gw.origin, tile)) as any).previewBlobId ?? ''), 'the read wrote what the screen shows').not.toBe(before);
}

test("a live tile another screen shows writes its preview on a change, and nothing once it is not shown @timing", async ({ electronApp, gw, window, home }, testInfo) => {
  test.setTimeout(240_000);
  const token = await loginToken(gw.origin, homePassword(home));
  const password = homePassword(home);
  const page = await servePage();
  const b = await screenB(gw.origin, token);
  const out = (kind: string) => (n: string) => testInfo.outputPath(`${kind}-${n}`);
  try {
    await b.gw.enterSource('code (files)');
    await gw.enterSource('home');
    const f = await gw.focused();
    const cx = Math.round(f.cx);
    const cy = Math.round(f.cy);

    await gw.openMenu();
    await gw.dragCreate('url', cx, cy);
    await gw.descendCell(cx, cy);
    await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
    await window.fill('#gw-url-input', page.url);
    await window.locator('#gw-url-form').evaluate((el: HTMLFormElement) => el.requestSubmit());
    await expect
      .poll(() => electronApp.evaluate((_e, id) => !!(globalThis as any).__gwRegistry.webContentsFor(id)?.getURL().startsWith('http://127.0.0.1'), f.id), { timeout: 15_000 })
      .toBe(true);
    await gw.waitIdle();
    const url = tileAt(await gw.getGrid(f.gridID), 'url', cx, cy)!.id;
    const colours = ['#2b39c0', '#27ae60', '#f1c40f'];
    await needed({
      window, gw, token, b, out: out('url'), tile: url, password,
      change: (n) => pageEval(electronApp, f.id, `document.body.style.background = '${colours[n - 1]}'`),
    });
    await gw.ascendViaCrumb();

    await gw.openMenu();
    await gw.dragCreate('shell', cx + 2, cy);
    await gw.descendCell(cx + 2, cy);
    await gw.shellAttached();
    const shell = tileAt(await gw.getGrid(f.gridID), 'shell', cx + 2, cy)!.id;
    await needed({
      window, gw, token, b, out: out('shell'), tile: shell, password,
      change: async (n) => {
        await window.keyboard.type(`printf '%s\\n' needed-${n}`);
        await window.keyboard.press('Enter');
        await gw.waitShellLine(`needed-${n}`);
      },
    });
  } finally {
    page.close();
    await b.browser.close();
  }
});
