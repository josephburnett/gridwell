import type { ElectronApplication, Page } from '@playwright/test';
import * as http from 'node:http';
import { test, expect } from './fixtures';
import { homePassword } from './fixtures';
import type { GridwellDriver } from './driver';
import { Agent, AgentRefusal, Hand, holding } from './agent';
import { XPointer } from './xpointer';
import { tileAt } from './oracle';

// An agent and a live web page in the desktop app (CLAUDE.md, Experience,
// sessions): an agent holding the screen presses, drags, wheels and types
// into the page as the user's mouse and keys do, main injecting each into
// the view, and none of it takes the screen back.

// PAGE is the page a live url tile shows here: a red field with an input.
const PAGE = `<!doctype html><title>agent page</title>
<body style="margin:0;background:#c0392b;height:3000px">
<input id="i" style="position:absolute;left:20px;top:20px;width:200px;height:24px;font-size:16px">
<script>
window.__gwLog = [];
for (const t of ['pointerdown', 'mouseup']) addEventListener(t, () => window.__gwLog.push(t));
</script>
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

// An agent sees a live page through its tile's preview (Joe, 2026-12-20, of
// look's picture: "remove."): look gives the live rect, read_tiles the
// preview with its size, and a page left and opened again in the same pane
// has a preview of the rect's shape at the screen's pixel ratio, so a point
// in it maps to the screen point press takes.
test("a live page's preview maps to the live rect look gives", async ({ electronApp, gw, window, home }) => {
  const page = await servePage();
  try {
    await gw.enterSource('home');
    const f = await gw.focused();
    const paneId = await livePage(electronApp, gw, window, page.url);
    const tile = tileAt(await gw.getGrid(f.gridID), 'url', Math.round(f.cx), Math.round(f.cy))!.id;
    await gw.ascendViaCrumb();
    await gw.descendCell(Math.round(f.cx), Math.round(f.cy));
    const agent = new Agent(new URL(window.url()).origin, homePassword(home));
    const sight = await agent.call('look', { session: await agent.session() });
    const live = sight.panes.find((p: any) => p.id === paneId)?.live;
    expect(live?.kind).toBe('page');
    const b = await viewBounds(electronApp, paneId);
    expect([live.rect.w, live.rect.h]).toEqual([b.width, b.height]);
    const [read] = (await agent.call('read_tiles', { ids: [tile], preview: true })).tiles;
    const dpr = await window.evaluate(() => (globalThis as any).devicePixelRatio as number);
    expect(Math.abs(read.preview_width - live.rect.w * dpr), `preview ${read.preview_width}×${read.preview_height}, rect ${live.rect.w}×${live.rect.h}`).toBeLessThanOrEqual(2);
    expect(Math.abs(read.preview_height - live.rect.h * dpr)).toBeLessThanOrEqual(2);
  } finally {
    page.close();
  }
});

// pageEval runs js in the url pane's page, and pageLog is what its listeners
// heard.
const pageEval = (electronApp: ElectronApplication, id: string, js: string) =>
  electronApp.evaluate((_e, [id, js]) => (globalThis as any).__gwRegistry.webContentsFor(id).executeJavaScript(js), [id, js]);
const pageLog = (electronApp: ElectronApplication, id: string): Promise<string[]> => pageEval(electronApp, id, 'window.__gwLog');

// handPress is the user's own press at a point of the screen, the OS's
// pointer (xpointer.ts), an input main did not inject.
async function handPress(electronApp: ElectronApplication, at: { x: number; y: number }): Promise<void> {
  const xp = await XPointer.open(electronApp);
  try {
    await xp.move(at.x, at.y);
    await xp.down(1);
    await xp.up(1);
  } finally {
    xp.close();
  }
}

// heldBeside leaves the url pane unfocused beside a new one, and an agent
// holding the screen.
async function heldBeside(electronApp: ElectronApplication, gw: GridwellDriver, window: Page, home: string, address: string) {
  const urlPane = await livePage(electronApp, gw, window, address);
  await gw.splitFocusedPaneVertical();
  await gw.waitIdle();
  expect((await gw.focused()).id).not.toBe(urlPane);
  const h = await holding(window, new Agent(new URL(window.url()).origin, homePassword(home)));
  return { urlPane, h };
}

test("an agent's press reaches the live page, moves pane focus to it, and keeps the screen", async ({ electronApp, gw, window, home }) => {
  const page = await servePage();
  try {
    const { urlPane, h } = await heldBeside(electronApp, gw, window, home, page.url);
    const s = await h.press({ pane: urlPane });
    await expect.poll(() => pageLog(electronApp, urlPane)).toEqual(['pointerdown', 'mouseup']);
    expect(s.panes.find((p: any) => p.id === urlPane).focused, 'the press moved pane focus').toBe(true);
    expect(s.control.state, "the agent's press took the screen back").toBe('taken');
    await expect(window.locator('#gw-control-box')).toHaveCount(1);
    // Its wheel scrolls the page, as the user's does.
    await h.wheel({ pane: urlPane }, 400);
    await expect.poll(() => pageEval(electronApp, urlPane, 'window.scrollY')).toBeGreaterThan(0);
  } finally {
    page.close();
  }
});

test("an agent's right-drag from a live page's edge splits as the mouse's does", async ({ electronApp, gw, window, home }) => {
  const page = await servePage();
  try {
    const { urlPane, h } = await heldBeside(electronApp, gw, window, home, page.url);
    const s0 = await h.look();
    const p = s0.panes.find((x: any) => x.id === urlPane);
    const s = await h.press({ pane: urlPane, edge: 'top' }, { button: 'right', to: { point: { x: p.rect.x + p.rect.w / 2, y: p.rect.y + p.rect.h / 2 } } });
    expect(s.panes.length).toBe(s0.panes.length + 1);
    expect(s.control.state).toBe('taken');
  } finally {
    page.close();
  }
});

// longPageDrag starts a long right-drag from the page's edge, which split
// would add a pane; interrupted partway it splits nothing.
// The drag plays for about half a second, a frame a step, and the two tests
// that interrupt it need the interruption to land inside that, so they are
// @timing: on a loaded machine the abort arrived after the drop.
async function longPageDrag(h: Hand, urlPane: string, signal?: AbortSignal) {
  const s = await h.look();
  const p = s.panes.find((x: any) => x.id === urlPane);
  const to = { point: { x: p.rect.x + p.rect.w / 2, y: p.rect.y + p.rect.h - 20 } };
  const pressing = h.press({ pane: urlPane, edge: 'top' }, { button: 'right', to }, signal).then(
    () => 'answered',
    (e: unknown) => (e instanceof AgentRefusal ? e.text : String(e)),
  );
  return { n: s.panes.length, pressing };
}

test("the user's press on the page mid-drag takes the screen back and the drag splits nothing @timing", async ({ electronApp, gw, window, home }) => {
  const page = await servePage();
  try {
    const { urlPane, h } = await heldBeside(electronApp, gw, window, home, page.url);
    const { n, pressing } = await longPageDrag(h, urlPane);
    await expect.poll(() => pageLog(electronApp, urlPane), { intervals: [10] }).toContain('pointerdown');
    await window.waitForTimeout(100);
    const live = (await gw.panes()).find((p) => p.id === urlPane)!;
    await handPress(electronApp, { x: live.x + 40, y: live.y + live.h / 2 });
    expect(await pressing).toMatch(/^taken back/);
    await expect(window.locator('#gw-control-box')).toHaveCount(0);
    await gw.waitIdle();
    expect((await gw.panes()).length, 'the cancelled drag split the pane').toBe(n);
  } finally {
    page.close();
  }
});

test("an agent's call ending mid-drag on the page lets go and splits nothing, and the screen stays its @timing", async ({ electronApp, gw, window, home }) => {
  const page = await servePage();
  try {
    const { urlPane, h } = await heldBeside(electronApp, gw, window, home, page.url);
    const ctl = new AbortController();
    const { n, pressing } = await longPageDrag(h, urlPane, ctl.signal);
    await expect.poll(() => pageLog(electronApp, urlPane), { intervals: [10] }).toContain('pointerdown');
    await window.waitForTimeout(100);
    ctl.abort();
    await pressing;
    // Main let go of the agent's button on the page.
    await expect.poll(() => pageLog(electronApp, urlPane)).toContain('mouseup');
    await gw.waitIdle();
    expect((await gw.panes()).length, 'the abandoned drag split the pane').toBe(n);
    expect((await h.look()).control.state).toBe('taken');
  } finally {
    page.close();
  }
});

// An agent's typing reaches the page's focused field as the user's does,
// its keys edit there, and no record a dump reads spells what it typed.
test("an agent types into a live page's field, and the dump spells none of it", async ({ electronApp, gw, window, home }) => {
  const page = await servePage();
  try {
    const { urlPane, h } = await heldBeside(electronApp, gw, window, home, page.url);
    const s0 = await h.look();
    const live = s0.panes.find((x: any) => x.id === urlPane).live;
    // The field's middle, at the view's own zoom.
    const zoom = await electronApp.evaluate((_e, id) => (globalThis as any).__gwRegistry.webContentsFor(id).getZoomFactor(), urlPane);
    let s = await h.press({ point: { x: live.rect.x + 120 * zoom, y: live.rect.y + 32 * zoom } });
    expect(s.keyboard).toEqual({ owner: 'page', pane: urlPane });
    await expect.poll(() => pageEval(electronApp, urlPane, 'document.activeElement && document.activeElement.id')).toBe('i');
    s = await h.type('swordfish');
    expect(s.control.state).toBe('taken');
    await expect.poll(() => pageEval(electronApp, urlPane, "document.getElementById('i').value")).toBe('swordfish');
    await h.key('Backspace', 'Backspace');
    await expect.poll(() => pageEval(electronApp, urlPane, "document.getElementById('i').value")).toBe('swordfi');
    const dump = await h.agent.call('dump', { limit: 2000 });
    expect(JSON.stringify(dump)).not.toContain('swordfi');
  } finally {
    page.close();
  }
});
