import type { ElectronApplication, Page } from '@playwright/test';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { test, expect } from './fixtures';
import type { GridwellDriver } from './driver';
import { makeRunDir } from './homes';
import { XPointer } from './xpointer';

// A left press in an unfocused pane's live url view focuses that pane, on any
// page and from any frame of it: a page that cancels pointerdown, a same-site
// iframe, which no top-frame listener hears, a cross-site iframe and the PDF
// viewer, each a frame with a widget of its own that the view's input-event
// does not hear, and a press while a transition animates. The press is the X
// server's pointer (xpointer.py), so the OS routes it to the widget under it
// as it routes the user's; a sendInputEvent into the view's webContents lands
// in the main frame's widget whatever lies under the point.

// liveUnfocused makes a live url pane on address, read back by marker, and
// splits focus off it, answering the url pane's id and the url tile's cell.
async function liveUnfocused(
  electronApp: ElectronApplication,
  gw: GridwellDriver,
  window: Page,
  marker: string,
  address = `${gw.origin}/wasm_exec.js?${marker}=1`,
): Promise<{ urlPaneId: string; cx: number; cy: number }> {
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', address);
  await window.locator('#gw-url-form').evaluate((fm: HTMLFormElement) => fm.requestSubmit());
  return goneUnfocused(electronApp, gw, marker, cx, cy);
}

// goneUnfocused waits for the focused pane's view on marker to load and splits
// focus off it.
async function goneUnfocused(electronApp: ElectronApplication, gw: GridwellDriver, marker: string, cx: number, cy: number) {
  const live = () =>
    electronApp.evaluate(
      ({ webContents }, m) => webContents.getAllWebContents().some((w) => w.getURL().includes(m) && !w.isLoadingMainFrame()),
      marker,
    );
  await expect.poll(live, { timeout: 15_000 }).toBe(true);
  const urlPaneId = (await gw.focused()).id;
  await gw.splitFocusedPaneVertical();
  await gw.waitIdle();
  expect((await gw.focused()).id, 'the split moved focus off the url pane').not.toBe(urlPaneId);
  return { urlPaneId, cx, cy };
}

type Frame = 'top' | 'same-site iframe' | 'cross-site iframe';

// armPage arms a pointerdown counter in the page, or in an iframe covering it,
// cancelling each pointerdown when asked.
async function armPage(electronApp: ElectronApplication, gw: GridwellDriver, a: { marker: string; cancels: boolean; frame: Frame }): Promise<void> {
  // Another host of the same node is another site, so its frame gets a
  // process and a widget of its own.
  const u = new URL(gw.origin);
  u.hostname = u.hostname === 'localhost' ? '127.0.0.1' : 'localhost';
  const counter = `window.__gwPointerdowns = 0;
    window.addEventListener('pointerdown', (e) => {
      window.__gwPointerdowns++;
      if (${a.cancels}) e.preventDefault();
    });
    true`;
  await electronApp.evaluate(
    async ({ webContents }, a) => {
      const wc = webContents.getAllWebContents().find((w) => w.getURL().includes(a.marker))!;
      if (a.frame === 'top') {
        await wc.executeJavaScript(a.counter);
        return;
      }
      await wc.executeJavaScript(`new Promise((r) => {
        const f = document.createElement('iframe');
        f.style.cssText = 'position:fixed;left:0;top:0;width:100vw;height:100vh;border:0;margin:0';
        f.onload = () => r(true);
        ${a.frame === 'same-site iframe' ? `f.srcdoc = '<body style="margin:0;height:100vh">inner</body>'` : `f.src = ${JSON.stringify(a.inner)}`};
        document.body.appendChild(f);
      })`);
      const inner = wc.mainFrame.frames[0];
      if (a.frame === 'cross-site iframe' && inner.processId === wc.mainFrame.processId) throw new Error('the cross-site iframe shares the page process');
      await inner.executeJavaScript(a.counter);
    },
    { ...a, counter, inner: `${u.origin}/wasm_exec.js?inner=1` },
  );
}

// pointerdowns is how many the armed frame has seen.
function pointerdowns(electronApp: ElectronApplication, marker: string, frame: Frame): Promise<number> {
  return electronApp.evaluate(
    ({ webContents }, a) => {
      const wc = webContents.getAllWebContents().find((w) => w.getURL().includes(a.marker))!;
      return (a.frame === 'top' ? wc.mainFrame : wc.mainFrame.frames[0]).executeJavaScript('window.__gwPointerdowns') as Promise<number>;
    },
    { marker, frame },
  );
}

// pressView presses the left button with the X pointer at (dx, dy) inside
// paneId's view, or at its middle.
async function pressView(electronApp: ElectronApplication, paneId: string, at?: { dx: number; dy: number }): Promise<void> {
  const v = await electronApp.evaluate((_e, id) => (globalThis as any).__gwRegistry.viewBoundsFor(id), paneId);
  expect(v && v.x >= 0, 'the view is on the pane').toBe(true);
  const x = v.x + (at?.dx ?? v.width / 2);
  const y = v.y + (at?.dy ?? v.height / 2);
  const xp = await XPointer.open(electronApp);
  try {
    await xp.move(x, y + 20);
    await xp.move(x, y);
    await xp.down(1);
    await xp.up(1);
  } finally {
    xp.close();
  }
}

for (const [label, cancels, frame] of [
  ['', false, 'top'],
  [' when the page cancels pointerdown', true, 'top'],
  [' from inside a same-site iframe', false, 'same-site iframe'],
  [' from inside a cross-site iframe', false, 'cross-site iframe'],
] as const) {
  test(`a left press in an unfocused live url pane focuses it${label}`, async ({ electronApp, gw, window }) => {
    const marker = `gwe2eleftfocus${cancels ? 'cancel' : frame.replace(/[^a-z]/g, '')}`;
    await gw.enterSource('home');
    const { urlPaneId } = await liveUnfocused(electronApp, gw, window, marker);
    await armPage(electronApp, gw, { marker, cancels, frame });
    await pressView(electronApp, urlPaneId, { dx: 60, dy: 60 });
    await expect.poll(() => pointerdowns(electronApp, marker, frame), { message: 'the press reached the frame' }).toBe(1);
    await expect.poll(() => gw.focused().then((p) => p.id), { timeout: 5_000 }).toBe(urlPaneId);
  });
}

// The other pane descends, its transition stretched long enough to press
// through, and the press in the live view still moves focus.
test('a left press in an unfocused live url pane focuses it while a transition runs', async ({ electronApp, gw, window }) => {
  const marker = 'gwe2eleftfocustrans';
  await gw.enterSource('home');
  const { urlPaneId, cx, cy } = await liveUnfocused(electronApp, gw, window, marker);
  // The split ascends the copied place, so the other pane shows the url
  // tile's grid; a click on the tile descends there.
  const tile = await gw.cellCenter((await gw.focused()).id, cx, cy);
  await window.evaluate(() => (window as any).__gridwellTest.setTransitionMs(4000));
  try {
    await window.mouse.click(tile.x, tile.y);
    await expect.poll(() => window.evaluate(() => (window as any).__gridwellTest.idleDetail().transition)).toBe(true);
    await pressView(electronApp, urlPaneId);
    const during = await window.evaluate(() => (window as any).__gridwellTest.idleDetail().transition);
    expect(during, 'the press landed while the transition ran').toBe(true);
    await expect.poll(() => gw.focused().then((p) => p.id), { timeout: 1_500 }).toBe(urlPaneId);
  } finally {
    await window.evaluate(() => (window as any).__gridwellTest.setTransitionMs(350));
  }
});

// A one-page PDF with no text, as small as a reader still opens.
const PDF = [
  '%PDF-1.4',
  '1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj',
  '2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj',
  '3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj',
  'trailer<</Root 1 0 R>>',
  '%%EOF',
].join('\n');

test.describe('a PDF the node serves', () => {
  const siteDir = makeRunDir();
  fs.writeFileSync(path.join(siteDir, 'page.pdf'), PDF);
  test.use({ filesRoots: [{ root: siteDir, label: 'site' }] });

  // The PDF viewer is frames of their own inside the view, each with its widget.
  test('a left press in an unfocused PDF pane focuses it', async ({ electronApp, gw }) => {
    await gw.enterSource('site (files)');
    const f = await gw.focused();
    const page = (await gw.getGrid(f.gridID)).tiles!.find((t) => t.altText === 'page.pdf')!;
    const cx = Number(page.x ?? 0);
    const cy = Number(page.y ?? 0);
    await gw.descendCell(cx, cy);
    const { urlPaneId } = await goneUnfocused(electronApp, gw, '/content/', cx, cy);
    await expect
      .poll(
        () =>
          electronApp.evaluate(({ webContents }) => {
            const wc = webContents.getAllWebContents().find((w) => w.getURL().includes('/content/'))!;
            return wc.mainFrame.framesInSubtree.length;
          }),
        { message: 'the viewer is in its frames' },
      )
      .toBeGreaterThan(1);
    await pressView(electronApp, urlPaneId);
    await expect.poll(() => gw.focused().then((p) => p.id), { timeout: 5_000 }).toBe(urlPaneId);
  });
});
