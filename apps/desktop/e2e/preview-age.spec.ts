import type { ElectronApplication, Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import * as fs from 'node:fs';
import * as http from 'node:http';
import * as path from 'node:path';
import { test, expect, homePassword, loginToken } from './fixtures';
import type { GridwellDriver } from './driver';
import { tileAt } from './oracle';
import { dumpNow } from './trace';

// The age of a live tile's preview, read from a dump alone by
// scripts/preview-ages.mjs (Joe, 2026-12-20: "I want you to verify that
// previews are indeed kept up to date. do you have enough metrics in a log
// dump to verify?"). What the code promises today: a live url or shell tile
// writes no preview while it stays live, whatever its page or terminal
// does, so its preview ages for as long as it is live; the ascent that
// leaves it captures it once, posted, and the node writes that capture, so
// the preview is fresh again from then.

const SCRIPT = path.resolve(__dirname, '../../../scripts/preview-ages.mjs');
const LIVE_MS = 4_000;

type Report = {
  tile: string;
  kind: string;
  spans: number;
  liveMs: number;
  captures: Record<string, number>;
  writes: number;
  maxAgeMs: number;
  detail: { spans: { from: number; to: number }[]; captures: { t: number; bytes: number; posted: boolean }[]; writes: { t: number; bytes: number }[] };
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
  expect(live!.writes, 'a preview written while the tile is live').toBe(0);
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

test("a live tile's preview ages while it is live and is written when it is left", async ({ electronApp, gw, window, home }, testInfo) => {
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
