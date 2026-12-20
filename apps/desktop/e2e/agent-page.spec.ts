import type { ElectronApplication, Page } from '@playwright/test';
import * as http from 'node:http';
import { test, expect } from './fixtures';
import { homePassword } from './fixtures';
import type { GridwellDriver } from './driver';
import { Agent, picturePixel } from './agent';

// An agent and a live web page in the desktop app (CLAUDE.md, Experience,
// sessions): look's picture shows the page as the user sees it, over the
// canvas, and changes nothing on the screen.

// PAGE is the page a live url tile shows here: a red field with an input.
const PAGE = `<!doctype html><title>agent page</title>
<body style="margin:0;background:#c0392b;height:100vh">
<input id="i" style="position:absolute;left:20px;top:20px;width:200px;font-size:16px">
</body>`;

// servePage serves PAGE on a port of its own, so the view loads a page no
// node serves.
async function servePage(): Promise<{ url: string; close: () => void }> {
  const server = http.createServer((_req, res) => {
    res.writeHead(200, { 'Content-Type': 'text/html' });
    res.end(PAGE);
  });
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  return { url: `http://127.0.0.1:${(server.address() as { port: number }).port}/`, close: () => server.close() };
}

// livePage descends the focused pane into a new url tile on address and
// waits for its view to load, answering the pane's id.
async function livePage(electronApp: ElectronApplication, gw: GridwellDriver, window: Page, address: string): Promise<string> {
  await gw.enterSource('home');
  const p = await gw.focused();
  const cx = Math.round(p.cx);
  const cy = Math.round(p.cy);
  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', address);
  await window.locator('#gw-url-form').evaluate((f: HTMLFormElement) => f.requestSubmit());
  const loaded = () =>
    electronApp.evaluate(
      (_e, id) => {
        const wc = (globalThis as any).__gwRegistry.webContentsFor(id);
        return !!wc && wc.getURL().startsWith('http://127.0.0.1') && !wc.isLoadingMainFrame();
      },
      p.id,
    );
  await expect.poll(loaded, { timeout: 15_000 }).toBe(true);
  await gw.waitIdle();
  return p.id;
}

const viewBounds = (electronApp: ElectronApplication, id: string) =>
  electronApp.evaluate((_e, id) => (globalThis as any).__gwRegistry.viewBoundsFor(id), id);

test("look's picture shows the live page over the canvas, at its scale, and changes nothing", async ({ electronApp, gw, window, home }) => {
  const page = await servePage();
  try {
    const paneId = await livePage(electronApp, gw, window, page.url);
    const agent = new Agent(new URL(window.url()).origin, homePassword(home));
    const session = await agent.session();
    const before = { bounds: await viewBounds(electronApp, paneId), focused: (await gw.focused()).id };

    const { sight, jpegBase64 } = await agent.picture(session);
    const pic = sight.picture;
    expect(Math.max(pic.width, pic.height)).toBeLessThanOrEqual(1568);
    expect(pic.width).toBe(Math.round(sight.width * pic.scale));
    expect(pic.holes ?? [], 'the desktop pictures the page whole').toEqual([]);
    const live = sight.panes.find((p: any) => p.id === paneId).live;
    expect(live.kind).toBe('page');
    expect(live.parked ?? false).toBe(false);

    // The page's red at the middle of its view, at the picture's scale; the
    // canvas's bar beneath it is not red.
    const mid = await picturePixel(window, jpegBase64, (live.rect.x + live.rect.w / 2) * pic.scale, (live.rect.y + live.rect.h / 2) * pic.scale);
    expect(mid.w).toBe(pic.width);
    expect(mid.h).toBe(pic.height);
    const near = (got: number[], want: number[]) => got.every((v, i) => Math.abs(v - want[i]) < 40);
    expect(near(mid.rgb, [0xc0, 0x39, 0x2b]), `the page's middle reads ${mid.rgb}`).toBe(true);
    const bar = sight.bar.rect;
    const under = await picturePixel(window, jpegBase64, (bar.x + 4) * pic.scale, (bar.y + bar.h / 2) * pic.scale);
    expect(near(under.rgb, [0xc0, 0x39, 0x2b]), 'the bar is drawn as the page').toBe(false);

    // Nothing moved: the view on screen where it was, the focus where it was,
    // and no box.
    expect(await viewBounds(electronApp, paneId)).toEqual(before.bounds);
    expect((await gw.focused()).id).toBe(before.focused);
    expect(await window.evaluate(() => !!document.getElementById('gw-control-box'))).toBe(false);
  } finally {
    page.close();
  }
});
