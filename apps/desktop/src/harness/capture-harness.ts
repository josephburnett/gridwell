// Integration harness for the registry: a real Electron main process, a real
// WebContentsView, and the scenarios below run against them. It prints
// "HARNESS PASS" or "HARNESS FAIL: ..." and exits 0 or 1.
//
//   npm run build && xvfb-run -a electron dist/harness/capture-harness.js
import { app, BaseWindow, BrowserWindow, ipcMain, Menu, WebContentsView } from 'electron';
import type { WebContents } from 'electron';
import * as fs from 'node:fs';
import * as http from 'node:http';
import * as os from 'node:os';
import * as path from 'node:path';
import { WebviewRegistry } from '../main/webviews';
import { AgentBox } from '../main/agentbox';
import { captureAttempt, describeAttempt } from '../main/capture';
import { registerWebviewIpc } from '../main/register';
import type { TraceEvent } from '../main/trace';
import { VIEW, type ErrorEvent, type FrameEvent, type NavEvent, type ViewPress } from '../main/ipc';
import { PARK_COORD, SESSION_PARTITION } from '../main/viewutil';
import { FOCUS_SETTLE_MS } from '../main/focusguard';
import { hostWindow } from './host';

// A throwaway Chromium profile per run, set before app is ready: the
// storage-flush scenario asserts what is on disk under SESSION_PARTITION, and a
// previous run's bytes would answer for this one. The sweep runs at the start
// because app.exit() runs no process 'exit' handler, and Chromium writes a
// fresh profile skeleton on its way out anyway.
const PROFILE_PREFIX = 'gridwell-harness-';
for (const name of fs.readdirSync(os.tmpdir())) {
  if (!name.startsWith(PROFILE_PREFIX)) continue;
  try {
    fs.rmSync(path.join(os.tmpdir(), name), { recursive: true, force: true });
  } catch {
    // Another harness may be running; its profile is not ours to reclaim.
  }
}
const profileDir = fs.mkdtempSync(path.join(os.tmpdir(), PROFILE_PREFIX));
app.setPath('userData', profileDir);

// Chromium exposes the Touch and TouchEvent constructors only when touch events
// are on, which a real touchscreen does by detection. The production app sets no
// such switch, because detection is the product behavior.
app.commandLine.appendSwitch('touch-events', 'enabled');

const DATA_URL =
  'data:text/html,' +
  encodeURIComponent('<title>HarnessTitle</title><body style="margin:0;background:#c0392b">x</body>');

function fail(msg: string): never {
  console.error('HARNESS FAIL:', msg);
  app.exit(1);
  throw new Error(msg); // unreachable; satisfies never
}

// A load is an event, so waiting for it costs a cold machine nothing. A frame
// is a budget, because Chromium announces no first paint. Keeping them apart,
// and the compositor's start apart from both (see host.ts), is what stops a
// cold runner from spending the paint budget on its first renderer.
const LOAD_BUDGET_MS = 30_000;
const FRAME_BUDGET_MS = 6_000;

// Resolves on the view's next did-finish-load. Every caller arms this in the
// same turn that started the navigation, and Chromium emits from the event
// loop, so the event cannot have fired already.
function loadFinished(wc: WebContents, what: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(
      () => reject(new Error(`no did-finish-load for ${what} within ${LOAD_BUDGET_MS}ms`)),
      LOAD_BUDGET_MS,
    );
    wc.once('did-finish-load', () => {
      clearTimeout(timer);
      resolve();
    });
  });
}

// The first paint of a freshly placed view. The load is awaited as an
// event first, so FRAME_BUDGET_MS bounds rendering alone, and a failure says
// which half ran out.
async function waitForFirstFrame(
  registry: WebviewRegistry,
  paneId: string,
  what: string,
): Promise<string> {
  const wc = registry.webContentsFor(paneId);
  if (!wc) fail(`${what}: no view registered for ${paneId}`);
  const loadStart = Date.now();
  await loadFinished(wc, what);
  const loadMs = Date.now() - loadStart;
  const frameStart = Date.now();
  // Every miss is tallied by kind, so a slow first paint on a runner says
  // whether the surface was absent, empty, or wedged.
  const misses = new Map<string, number>();
  const view = { webContents: wc } as unknown as WebContentsView;
  while (Date.now() - frameStart < FRAME_BUDGET_MS) {
    const attempt = await captureAttempt(view);
    if (attempt.kind === 'ok') {
      const jpeg = await registry.capture(paneId);
      if (jpeg.length === 0) fail(`${what}: the view has a frame, but the registry's capture returned none`);
      console.log(`${what}: loaded in ${loadMs}ms, first paint ${Date.now() - frameStart}ms after${tally(misses)}${gpuStatus()}`);
      return jpeg;
    }
    const key = describeAttempt(attempt);
    misses.set(key, (misses.get(key) ?? 0) + 1);
    await new Promise((r) => setTimeout(r, 100));
  }
  fail(`${what}: loaded in ${loadMs}ms, then produced no frame within ${FRAME_BUDGET_MS}ms${tally(misses)}${gpuStatus()}`);
}

// Hosts differ in whether Chromium composites on the GPU, so a first-frame
// timing is read beside the path that produced it.
function gpuStatus(): string {
  const gpu = app.getGPUFeatureStatus();
  return ` (gpu_compositing=${gpu.gpu_compositing} rasterization=${gpu.rasterization})`;
}

function tally(misses: Map<string, number>): string {
  if (misses.size === 0) return '';
  return '; missed: ' + [...misses].map(([k, n]) => `${n}x ${k}`).join(', ');
}

// How long /slow holds its body open. Long enough that a mirror tick lands
// inside the navigation on a loaded box, short enough not to pad the run.
const SLOW_BODY_MS = 1500;

// A data: url has an opaque origin, so it has no localStorage and no
// same-document navigation; the scenarios that need either need a real one.
// /slow commits and then keeps loading, which is the gap a mirror tick must
// not read.
async function startPage(): Promise<{ url: string; slowUrl: string; close: () => void }> {
  const server = http.createServer((req, res) => {
    res.writeHead(200, { 'Content-Type': 'text/html' });
    const body = '<title>HarnessPage</title><body>page</body>';
    if (req.url === '/slow') {
      setTimeout(() => res.end(body), SLOW_BODY_MS);
      return;
    }
    res.end(body);
  });
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  const port = (server.address() as { port: number }).port;
  const origin = `http://127.0.0.1:${port}`;
  return { url: `${origin}/`, slowUrl: `${origin}/slow`, close: () => server.close() };
}

app.whenReady().then(async () => {
  const navEvents: NavEvent[] = [];
  const win = await hostWindow().catch((e: unknown) => fail(String(e)));
  // The root webContents every registry here is given, as index.ts gives it
  // the canvas's.
  const rootView = new WebContentsView({ webPreferences: { sandbox: false } });
  win.contentView.addChildView(rootView);
  rootView.setBounds({ x: 0, y: 0, width: 800, height: 600 });
  await rootView.webContents.loadURL('data:text/html,' + encodeURIComponent('<title>root</title>root'));
  const registry = new WebviewRegistry(win, rootView.webContents, { onNav: (ev) => navEvents.push(ev) });

  await registry.place('pane1', 'u1/42', DATA_URL, { x: 0, y: 0, width: 800, height: 600 });

  const jpeg = await waitForFirstFrame(registry, 'pane1', 'first capture');

  // base64 of a JPEG starts with "/9j/".
  if (!jpeg.startsWith('/9j/')) fail(`capture is not JPEG base64 (got prefix ${jpeg.slice(0, 8)})`);
  console.log(`capture ok: ${jpeg.length} base64 chars`);

  // Give nav events a beat to arrive (title update).
  await new Promise((r) => setTimeout(r, 500));
  if (navEvents.length === 0) fail('no nav event fired');
  const last = navEvents[navEvents.length - 1];
  if (last.tileId !== 'u1/42') fail(`nav tileId wrong: ${last.tileId}`);
  console.log(`nav ok: title=${JSON.stringify(last.title)} url-prefix=${last.url.slice(0, 16)}`);

  // remove() returns a freeze snapshot.
  const freeze = await registry.remove('pane1');
  if (freeze.jpegBase64.length === 0) fail('freeze snapshot empty');
  if (registry.has('pane1')) fail('pane still registered after remove');
  console.log(`freeze ok: ${freeze.jpegBase64.length} base64 chars, title=${JSON.stringify(freeze.title)}`);

  // ── goBack walks the view's real navigation history ─────────────────────
  // The bar's back button and the context menu's Back share one owner, pinned
  // here against Electron's navigationHistory on a real view.
  const FIRST_URL = 'data:text/html,' + encodeURIComponent('<title>First</title>first');
  const SECOND_URL = 'data:text/html,' + encodeURIComponent('<title>Second</title>second');
  await registry.place('paneb', 'u1/46', FIRST_URL, { x: 0, y: 0, width: 400, height: 300 });
  const wcb = registry.webContentsFor('paneb')!;
  const loaded = (url: string) => loadFinished(wcb, url.slice(0, 40));
  if (wcb.getURL() !== FIRST_URL) await loaded(FIRST_URL);
  const second = loaded(SECOND_URL);
  await wcb.loadURL(SECOND_URL);
  await second;
  if (wcb.getURL() !== SECOND_URL) fail(`second load did not land (url ${wcb.getURL().slice(0, 40)})`);
  const back = loaded(FIRST_URL);
  registry.goBack('paneb');
  await back;
  if (wcb.getURL() !== FIRST_URL) fail(`goBack did not return to the first url (url ${wcb.getURL().slice(0, 40)})`);
  registry.goBack('paneb'); // at the start of the history: a no-op, never a throw
  await registry.remove('paneb');
  console.log('goBack ok: second → first, no-op at the start');

  // ── reload shows the page its source changed, in the same view ──────────
  // A served page whose source says it changed loads again at the address the
  // descent opened (urlview.PageMoved); the server answers each load anew.
  let served = 0;
  const changing = http.createServer((_req, res) => {
    served++;
    res.writeHead(200, { 'Content-Type': 'text/html' });
    res.end(`<title>Thread</title><body>version ${served}</body>`);
  });
  await new Promise<void>((r) => changing.listen(0, '127.0.0.1', () => r()));
  const threadUrl = `http://127.0.0.1:${(changing.address() as { port: number }).port}/content/tok/p%2F~dA/`;
  await registry.place('paner', 'p/~dA', threadUrl, { x: 0, y: 0, width: 400, height: 300 });
  const wcr = registry.webContentsFor('paner')!;
  await loadFinished(wcr, 'the thread');
  const firstBody = await wcr.executeJavaScript('document.body.textContent');
  const reloaded = loadFinished(wcr, 'the reloaded thread');
  registry.reload('paner', threadUrl);
  await reloaded;
  const reloadedBody = await wcr.executeJavaScript('document.body.textContent');
  if (registry.webContentsFor('paner') !== wcr) fail('reload replaced the view');
  if (firstBody === reloadedBody) fail(`reload still shows ${JSON.stringify(firstBody)}`);
  if (wcr.getURL() !== threadUrl) fail(`reload landed at ${wcr.getURL()}, want ${threadUrl}`);
  await registry.remove('paner');
  changing.close();
  console.log(`reload ok: ${JSON.stringify(firstBody)} → ${JSON.stringify(reloadedBody)} in the same view`);

  // ── a view placed while an overlay is open starts parked ────────────────
  // A view placed while the menu is open must land at PARK_COORD, never on
  // top of the canvas overlay for even one round trip.
  const hiddenBounds = { x: 10, y: 20, width: 300, height: 200 };
  await registry.place('pane1h', 'u1/45', DATA_URL, hiddenBounds, 0, '', true);
  const parked = registry.viewBoundsFor('pane1h');
  if (parked?.x !== PARK_COORD) fail(`place(hidden=true) did not park the view (x=${parked?.x})`);
  registry.setHidden('pane1h', false);
  const shown = registry.viewBoundsFor('pane1h');
  if (shown?.x !== hiddenBounds.x || shown?.y !== hiddenBounds.y) {
    fail(`un-park after a hidden place landed at (${shown?.x},${shown?.y}), want (${hiddenBounds.x},${hiddenBounds.y})`);
  }
  await registry.remove('pane1h');
  console.log('hidden place ok: parked at PARK_COORD, un-parked to its bounds');

  // ── a park moves the view off at once and still sends its preview ─────────
  // A parked pane draws the tile's cached preview, so a park asks for the frame
  // the view shows; a gesture draws where the view sat, so the view does not
  // wait on it, and the capture of a parked view still answers.
  const parkFrames: FrameEvent[] = [];
  const regPark = new WebviewRegistry(win, rootView.webContents, { onFrame: (ev) => parkFrames.push(ev) });
  const parkAt = { x: 10, y: 20, width: 300, height: 200 };
  await regPark.place('paneP', 'u1/50', DATA_URL, parkAt);
  await waitForFirstFrame(regPark, 'paneP', 'park scenario');
  regPark.setHidden('paneP', true);
  if (regPark.viewBoundsFor('paneP')?.x !== PARK_COORD) fail('the park waited on its preview');
  const parkDeadline = Date.now() + FRAME_BUDGET_MS;
  while (parkFrames.length === 0 && Date.now() < parkDeadline) {
    await new Promise((r) => setTimeout(r, 20));
  }
  if (parkFrames.length !== 1 || parkFrames[0].tileId !== 'u1/50' || !parkFrames[0].jpegBase64.startsWith('/9j/')) {
    fail(`a park sent ${parkFrames.length} frames, want one JPEG for u1/50`);
  }
  // A show puts it back where it was, whatever the capture is doing.
  regPark.setHidden('paneP', false);
  regPark.setHidden('paneP', true);
  regPark.setHidden('paneP', false);
  const reshown = regPark.viewBoundsFor('paneP');
  if (reshown?.x !== parkAt.x || reshown?.y !== parkAt.y) {
    fail(`a show after a park left the view at (${reshown?.x},${reshown?.y})`);
  }
  await regPark.remove('paneP');
  console.log('park ok: the view leaves at once and its preview is sent');

  // ── a page that closes itself ends its view, and says so once ─────────
  // A sign-in flow's last page calls window.close(), which destroys the
  // webContents under the registry. The entry goes at once, the renderer is
  // told, and every later call for the pane is a no-op: the mirror pump's
  // capture, the renderer's bounds, and the remove, which answers an empty
  // freeze the wasm side skips writing back.
  const deadErrs: ErrorEvent[] = [];
  const gone: string[] = [];
  const reg2 = new WebviewRegistry(win, rootView.webContents, {
    onError: (ev) => deadErrs.push(ev),
    onViewGone: (ev) => gone.push(`${ev.paneId} ${ev.tileId}`),
  });
  await reg2.place('pane2', 'u1/43', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  await waitForFirstFrame(reg2, 'pane2', 'self-close scenario');
  // Not awaited: the page is gone before the script's answer could return.
  reg2.webContentsFor('pane2')!.executeJavaScript('window.close()').catch(() => {});
  const goneBy = Date.now() + LOAD_BUDGET_MS;
  while (gone.length === 0 && Date.now() < goneBy) await new Promise((r) => setTimeout(r, 50));
  if (JSON.stringify(gone) !== JSON.stringify(['pane2 u1/43'])) fail(`the view's end was not announced once: ${JSON.stringify(gone)}`);
  if (reg2.has('pane2')) fail('the entry outlived the view the page closed');
  if ((await reg2.capture('pane2')) !== '') fail('a capture ran against the closed view');
  reg2.setBounds('pane2', { x: 0, y: 0, width: 500, height: 300 });
  const deadFreeze = await reg2.remove('pane2');
  if (deadFreeze.jpegBase64 !== '') fail('a closed view yielded a non-empty freeze');
  const said = deadErrs.map((e) => `${e.severity}: ${e.message}`);
  if (said.length !== 1 || !said[0].startsWith('info: the page closed itself')) {
    fail(`want the one notice that the page closed itself, got ${JSON.stringify(said)}`);
  }
  console.log('self-close ok: the entry retired, the renderer told, one notice, an empty freeze');

  // ── single-finger touch scroll over a live view ─────────────────────────
  // The whole seam: page TouchEvents, preload listener, IPC through the
  // production wiring, registry.touchScroll, sendInputEvent, Chromium scrolls.
  // It also pins the delta sign: drag the finger up, the offset must increase.
  const rootWin = new BrowserWindow({ show: false });
  const reg3 = new WebviewRegistry(win, rootView.webContents, {});
  registerWebviewIpc(reg3, rootWin.webContents, '', win, () => {}, new AgentBox(win));
  const TALL_URL =
    'data:text/html,' + encodeURIComponent('<body style="margin:0;height:20000px">tall</body>');
  await reg3.place('pane3', 'u1/44', TALL_URL, { x: 0, y: 0, width: 800, height: 600 });
  await waitForFirstFrame(reg3, 'pane3', 'touch scenario');
  const wc3 = reg3.webContentsFor('pane3')!;
  await wc3.executeJavaScript('window.scrollTo(0, 1000)');
  // The view sits at content (0,0), so screen equals the content origin plus
  // the client position.
  const cb3 = win.getContentBounds();
  await wc3.executeJavaScript(
    `(() => {
      const mk = (type, x, y) => {
        const t = new Touch({ identifier: 7, target: document.body,
          clientX: x, clientY: y, screenX: x + ${cb3.x}, screenY: y + ${cb3.y} });
        return new TouchEvent(type, { cancelable: true, bubbles: true,
          touches: type === 'touchend' ? [] : [t], changedTouches: [t] });
      };
      window.dispatchEvent(mk('touchstart', 400, 400));
      for (let i = 1; i <= 5; i++) window.dispatchEvent(mk('touchmove', 400, 400 - i * 40));
      window.dispatchEvent(mk('touchend', 400, 200));
    })()`,
  );
  let scrollY = 1000;
  const scrollDeadline = Date.now() + 6000;
  while (Date.now() < scrollDeadline) {
    scrollY = (await wc3.executeJavaScript('window.scrollY')) as number;
    if (scrollY > 1050) break;
    await new Promise((r) => setTimeout(r, 100));
  }
  if (scrollY < 950) fail(`touch scroll DIRECTION flipped: finger up must scroll down (scrollY ${scrollY})`);
  if (scrollY <= 1050) fail(`touch scroll did nothing (scrollY ${scrollY})`);
  console.log(`touch scroll ok: finger up 200px → scrollY 1000 → ${scrollY}`);
  await reg3.remove('pane3');
  rootWin.destroy();

  // ── a right press is the page's unless it becomes a drag ────────────────
  // Chromium fires contextmenu at the press here and on macOS, and at the
  // release on Windows. Both orders are driven in the page as events, then a
  // real press through the input pipeline. The page logs what reaches it.
  const rightDowns: unknown[] = [];
  const onRightdown = (_e: unknown, p: unknown) => rightDowns.push(p);
  const forwarded = (): number => rightDowns.length;
  ipcMain.on(VIEW.rightdown, onRightdown);
  const presses: ViewPress[] = [];
  const regRt = new WebviewRegistry(win, rootView.webContents, { onPress: (p) => presses.push(p) });
  await regRt.place('paneRt', 'u1/46', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  await waitForFirstFrame(regRt, 'paneRt', 'right press scenario');
  const wcRt = regRt.webContentsFor('paneRt')!;
  await wcRt.executeJavaScript(`(() => {
    window.__gwLog = [];
    for (const t of ['mousedown', 'mouseup', 'contextmenu']) {
      document.addEventListener(t, (e) => window.__gwLog.push(t + ' ' + e.clientX + ',' + e.clientY));
    }
  })()`);
  const pageLog = async (want: number): Promise<string[]> => {
    const log: string[] = [];
    const by = Date.now() + 3000;
    while (log.length < want && Date.now() < by) {
      log.push(...((await wcRt.executeJavaScript('window.__gwLog.splice(0)')) as string[]));
      await new Promise((r) => setTimeout(r, 50));
    }
    // Long enough for a contextmenu that should not come to arrive.
    await new Promise((r) => setTimeout(r, 200));
    return log.concat((await wcRt.executeJavaScript('window.__gwLog.splice(0)')) as string[]);
  };
  const at = (t: string, x: number, buttons: number) =>
    `document.body.dispatchEvent(new MouseEvent('${t}', { bubbles: true, cancelable: true, button: 2,
      buttons: ${buttons}, clientX: ${x}, clientY: 60, screenX: ${x + 1000}, screenY: 1060 }))`;
  // A mouse press is a pointerdown and then a mousedown, as the input
  // pipeline sends them; the preload hears the first.
  const down = (x: number) =>
    `document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, cancelable: true, button: 2,
      buttons: 2, pointerType: 'mouse', clientX: ${x}, clientY: 60, screenX: ${x + 1000}, screenY: 1060 }));` +
    at('mousedown', x, 2);
  await wcRt.executeJavaScript(down(60) + ';' + at('contextmenu', 60, 2));
  const pressLog = await pageLog(1);
  await wcRt.executeJavaScript(at('mouseup', 60, 0));
  const releaseLog = await pageLog(2);
  if (JSON.stringify(pressLog) !== JSON.stringify(['mousedown 60,60'])) {
    fail(`a contextmenu at the press reached the page before the release: ${JSON.stringify(pressLog)}`);
  }
  if (JSON.stringify(releaseLog) !== JSON.stringify(['contextmenu 60,60', 'mouseup 60,60'])) {
    fail(`a right-click did not hand the page its contextmenu at the release: ${JSON.stringify(releaseLog)}`);
  }
  await wcRt.executeJavaScript(
    [down(60), at('contextmenu', 60, 2), at('mousemove', 120, 2), at('mouseup', 120, 0)].join(';'),
  );
  const dragLog = await pageLog(2);
  if (JSON.stringify(dragLog) !== JSON.stringify(['mousedown 60,60', 'mouseup 120,60'])) {
    fail(`a right-drag let its contextmenu reach the page: ${JSON.stringify(dragLog)}`);
  }
  if (forwarded() !== 1) fail(`a right-drag was not forwarded once: ${forwarded()}`);
  // A contextmenu after the release was never held, so it passes untouched.
  await wcRt.executeJavaScript(
    [down(70), at('mouseup', 70, 0), at('contextmenu', 70, 0)].join(';'),
  );
  const lateLog = await pageLog(3);
  if (JSON.stringify(lateLog) !== JSON.stringify(['mousedown 70,60', 'mouseup 70,60', 'contextmenu 70,60'])) {
    fail(`a contextmenu after a right-click's release did not reach the page once: ${JSON.stringify(lateLog)}`);
  }
  // The page reads the point at the view's min-width zoom of one half.
  // The view sits at content (0,0), so the screen point is the content
  // origin plus the view's.
  const cbRt = win.getContentBounds();
  const inView = (x: number) => ({ x, y: 70, globalX: cbRt.x + x, globalY: cbRt.y + 70 });
  wcRt.sendInputEvent({ type: 'mouseDown', ...inView(80), button: 'right', clickCount: 1 } as any);
  wcRt.sendInputEvent({ type: 'mouseUp', ...inView(80), button: 'right', clickCount: 1 } as any);
  const realLog = await pageLog(3);
  if (JSON.stringify(realLog) !== JSON.stringify(['mousedown 160,140', 'contextmenu 160,140', 'mouseup 160,140'])) {
    fail(`a real right-click did not reach the page with one contextmenu: ${JSON.stringify(realLog)}`);
  }
  if (JSON.stringify(presses) !== JSON.stringify([{ paneId: 'paneRt', button: 2, x: 80, y: 70, buttons: 7 }])) {
    fail(`main did not name the real right press's pane once: ${JSON.stringify(presses)}`);
  }
  // A press inside an iframe reaches no top-frame listener: main still names
  // it, and the iframe's own preload forwards its right-drag.
  await wcRt.executeJavaScript(`new Promise((done) => {
    const f = document.createElement('iframe');
    f.style.cssText = 'position:fixed;left:0;top:0;width:100vw;height:100vh;border:0';
    f.onload = () => done(true);
    f.srcdoc = '<body style="margin:0;height:100vh">inner</body>';
    document.body.appendChild(f);
  })`);
  presses.length = 0;
  wcRt.sendInputEvent({ type: 'mouseDown', ...inView(80), button: 'left', clickCount: 1 } as any);
  wcRt.sendInputEvent({ type: 'mouseUp', ...inView(80), button: 'left', clickCount: 1 } as any);
  wcRt.sendInputEvent({ type: 'mouseDown', ...inView(80), button: 'right', clickCount: 1 } as any);
  for (let i = 1; i <= 8; i++) {
    wcRt.sendInputEvent({ type: 'mouseMove', ...inView(80 + i * 5), modifiers: ['rightButtonDown'] } as any);
    await new Promise((r) => setTimeout(r, 10));
  }
  wcRt.sendInputEvent({ type: 'mouseUp', ...inView(120), button: 'right', clickCount: 1 } as any);
  for (const by = Date.now() + 3000; forwarded() < 2 && Date.now() < by; ) await new Promise((r) => setTimeout(r, 50));
  const want = [
    { paneId: 'paneRt', button: 0, x: 80, y: 70, buttons: 7 },
    { paneId: 'paneRt', button: 2, x: 80, y: 70, buttons: 7 },
  ];
  if (JSON.stringify(presses) !== JSON.stringify(want)) {
    fail(`main did not name the presses inside an iframe: ${JSON.stringify(presses)}`);
  }
  if (forwarded() !== 2) fail(`a right-drag inside an iframe was not forwarded: ${forwarded()}`);
  ipcMain.removeListener(VIEW.rightdown, onRightdown);
  await regRt.remove('paneRt');
  console.log('right press ok: a click hands the page one contextmenu at the release, a drag none, from any frame');

  // ── the keyboard's owner holds OS focus, and nothing else keeps it ──────
  // Main is told the owner (setKeyboard) and makes it true. A view that grabs
  // focus without being the owner, with no press behind it, gives it back one
  // settle later: attaching a view hands the new widget focus, and so does a
  // page's own navigation. The orders below are the measured ones.
  const keyRecs: TraceEvent[] = [];
  const applied = () => keyRecs.filter((r) => r.kind === 'keyboard');
  const waitFor = async (ok: () => boolean, timeoutMs: number): Promise<boolean> => {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      if (ok()) return true;
      await new Promise((r) => setTimeout(r, 5));
    }
    return ok();
  };
  const settled = () => new Promise((r) => setTimeout(r, FOCUS_SETTLE_MS * 4));
  const regKb = new WebviewRegistry(win, rootView.webContents, {}, undefined, (ev) => keyRecs.push(ev));

  // A view placed on a pane the owner does not name gives the root its focus
  // back.
  await regKb.place('paneU', 'u1/47', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  await waitForFirstFrame(regKb, 'paneU', 'unowned place');
  const wcU = regKb.webContentsFor('paneU')!;
  wcU.focus(); // the grab Chromium makes as the widget attaches or navigates
  if (!(await waitFor(() => rootView.webContents.isFocused(), 3000))) fail('a view the owner does not name kept OS focus');
  if (!applied().some((r) => r.msg === 'steal:settle' && r.kv?.view === '')) {
    fail(`the root was not given focus back by the guard: ${JSON.stringify(applied())}`);
  }
  console.log('unowned grab ok: the root takes it back at the settle');

  // Named the owner, the view takes OS focus, and its own grab stands.
  keyRecs.length = 0;
  regKb.setKeyboard('paneU');
  if (!wcU.isFocused()) fail('the view the owner names did not take OS focus');
  if (applied().length !== 1 || applied()[0].msg !== 'told' || applied()[0].kv?.took !== 'true') {
    fail(`want one told record that took: ${JSON.stringify(applied())}`);
  }
  await settled();
  if (!wcU.isFocused()) fail('the owner view lost OS focus');
  console.log('owner ok: told, it takes OS focus and keeps it');

  // A page's grab while the root is the owner, with no press: taken back once,
  // and the confirmation finds nothing to do.
  regKb.setKeyboard('');
  if (!rootView.webContents.isFocused()) fail('the root, named the owner, did not take OS focus');
  keyRecs.length = 0;
  wcU.focus();
  await settled();
  if (!rootView.webContents.isFocused()) fail('a page grab kept OS focus from the root');
  if (applied().length !== 1) fail(`a page grab was taken back ${applied().length} times, want once`);
  console.log('page grab ok: taken back once, no chain');

  // The user's own click into a view the owner does not name: Chromium focuses
  // the widget first and the press arrives after, and the press is the user's,
  // so the view keeps it until the renderer names it.
  keyRecs.length = 0;
  wcU.focus();
  wcU.sendInputEvent({ type: 'mouseDown', x: 200, y: 150, button: 'left', clickCount: 1 });
  wcU.sendInputEvent({ type: 'mouseUp', x: 200, y: 150, button: 'left', clickCount: 1 });
  await settled();
  if (!wcU.isFocused()) fail("the user's own click did not leave the view holding OS focus");
  if (applied().length > 0) fail(`the user's own click was taken back (${applied().length}x)`);
  console.log('click ok: a press explains the focus, nothing taken back');

  // The owner's view removed while it holds OS focus: the root takes it, with
  // no press to give it one.
  regKb.setKeyboard('paneU');
  await regKb.remove('paneU');
  if (!rootView.webContents.isFocused()) fail("removing the owner's view left nobody holding the keyboard");
  console.log('remove ok: the root holds the keyboard after the owner view goes');

  // ── the view dies under the settle timer ────────────────────────────────
  // remove() cancels the timer only for a teardown that went through the
  // registry. A crash or a host-side close leaves it armed over a destroyed
  // WebContents, where every read throws uncaught inside a timer and hangs main
  // behind an error dialog.
  regKb.setKeyboard('');
  await regKb.place('paneH', 'u1/52', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  await waitForFirstFrame(regKb, 'paneH', 'died under settle');
  await settled();
  const wcH = regKb.webContentsFor('paneH')!;
  keyRecs.length = 0;
  const uncaught: string[] = [];
  const onUncaught = (err: Error) => uncaught.push(String(err));
  process.on('uncaughtException', onUncaught);
  wcH.focus();
  if (!(await waitFor(() => wcH.isFocused(), 3000))) fail('paneH: the grab never landed');
  wcH.close(); // destroyed behind the registry's back, timer still armed
  await new Promise((r) => setTimeout(r, 800));
  process.off('uncaughtException', onUncaught);
  if (uncaught.length > 0) fail(`the settle timer threw over a destroyed view: ${uncaught[0]}`);
  await regKb.remove('paneH');
  console.log('died-under-settle ok: no throw');

  // ── an unfocused window is never raised ──────────────────────────────────
  // Focusing a webContents raises its window, so an owner told while the
  // window is not focused waits for the window's own focus event.
  await regKb.place('paneW', 'u1/53', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  await waitForFirstFrame(regKb, 'paneW', 'unfocused window');
  await settled();
  win.blur();
  if (!(await waitFor(() => !win.isFocused(), 3000))) fail('setup: the window did not blur');
  regKb.setKeyboard('paneW');
  await settled();
  if (win.isFocused()) fail('an owner told while the window was not focused raised the window');
  win.focus();
  if (!(await waitFor(() => regKb.webContentsFor('paneW')!.isFocused(), 3000))) {
    fail("the window's focus did not give the owner its view");
  }
  await regKb.remove('paneW');
  regKb.setKeyboard('');
  console.log('unfocused window ok: nothing raised, the owner applied on the focus event');

  // ── a place() into a pane that already holds a view is loud ─────────────
  // The renderer closes a pane's live view before placing another, so this
  // branch is a renderer bug. The replaced view's freeze has no caller, so the
  // preview is lost and this report is the only evidence.
  const replaceErrs: ErrorEvent[] = [];
  const regR = new WebviewRegistry(win, rootView.webContents, { onError: (ev) => replaceErrs.push(ev) });
  await regR.place('paneR', 'u1/60', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  const replacedWc = regR.webContentsFor('paneR')!;
  await regR.place('paneR', 'u1/61', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  if (replaceErrs.length !== 1) fail(`a replaced live view reported ${replaceErrs.length} errors, want 1`);
  if (replaceErrs[0].source !== 'electron:webview') fail(`the replace report came from ${replaceErrs[0].source}`);
  if (!replaceErrs[0].message.includes('u1/60 → u1/61')) {
    fail(`the replace report does not name both tiles: ${replaceErrs[0].message}`);
  }
  // The replacement stands and the old view is gone: one entry, the new tile,
  // and the replaced renderer destroyed rather than left painting over it.
  if (regR.paneIds().length !== 1) fail(`the replace left ${regR.paneIds().length} entries for one pane`);
  if (regR.tileIdFor('paneR') !== 'u1/61') fail(`the replacement did not take (tile ${regR.tileIdFor('paneR')})`);
  if (regR.webContentsFor('paneR') === replacedWc) fail('the replaced view is still the registered one');
  if (!(await waitFor(() => replacedWc.isDestroyed(), 4000))) fail('the replaced view leaked: its webContents is alive');
  await regR.remove('paneR');
  console.log('place replace ok: reported, old view destroyed, replacement stands');

  // ── a refused back-stack is the only thing that says so ─────────────────
  // navigationHistory.restore rejects for an entry Chromium will not load, and
  // a url it refuses outright commits nothing and fires no did-fail-load, so
  // the pane sits blank: this report is the whole notice.
  const REFUSED_URL = 'view-source:http://127.0.0.1:1/';
  const refusedHistory = JSON.stringify({
    index: 1,
    entries: [
      { url: DATA_URL, title: 'HarnessTitle' },
      { url: REFUSED_URL, title: 'refused' },
    ],
  });
  const refuseErrs: ErrorEvent[] = [];
  const regRefuse = new WebviewRegistry(win, rootView.webContents, { onError: (ev) => refuseErrs.push(ev) });
  await regRefuse.place('paneS', 'u1/63', REFUSED_URL, { x: 0, y: 0, width: 400, height: 300 }, 0, refusedHistory);
  if (!(await waitFor(() => refuseErrs.length > 0, 8000))) {
    fail('a refused back-stack reported nothing: the pane is blank and the user is not told');
  }
  const refusal = refuseErrs[0];
  if (refusal.source !== 'electron:webview') fail(`the refusal came from ${refusal.source}`);
  if (!refusal.message.includes('paneS') || !refusal.message.includes('back-stack refused')) {
    fail(`the refusal does not name the pane and what happened: ${refusal.message}`);
  }
  if (!refusal.message.includes('ERR_')) fail(`the refusal carries no reason: ${refusal.message}`);
  // Nothing else speaks for this failure, which is why the report exists.
  await new Promise((r) => setTimeout(r, 1000));
  if (refuseErrs.length !== 1) {
    fail(`a refusal reported ${refuseErrs.length} times: ${JSON.stringify(refuseErrs.map((ev) => ev.message))}`);
  }
  // Nothing loaded, and the stack was left where Chromium refused it.
  const atRefuse = regRefuse.webContentsFor('paneS')!.getURL();
  if (!atRefuse.includes('127.0.0.1:1')) fail(`the refused entry is not what the pane sits on: ${atRefuse}`);
  await regRefuse.remove('paneS');
  console.log('restore refusal ok: reported once, with its reason, by nothing else');

  // ── setBounds returns early when nothing moved ──────────────────────────
  // syncURLViews calls setBounds every draw, so the equal-bounds early return
  // is the difference between a no-op and re-applying the composed zoom sixty
  // times a second. Zoom makes it observable, because applyMinWidthZoom is the
  // only thing in the registry that touches zoomFactor.
  const regB = new WebviewRegistry(win, rootView.webContents, {});
  const narrow = { x: 0, y: 0, width: 320, height: 300 };
  await regB.place('paneB2', 'u1/62', DATA_URL, narrow);
  const wcB = regB.webContentsFor('paneB2')!;
  if (!(await waitFor(() => wcB.getZoomFactor() < 1, 6000))) {
    fail(`the min-width zoom never applied (factor ${wcB.getZoomFactor()})`);
  }
  wcB.setZoomFactor(1);
  regB.setBounds('paneB2', { ...narrow });
  if (wcB.getZoomFactor() !== 1) fail('setBounds with equal bounds did work: the zoom was re-applied');
  regB.setBounds('paneB2', { ...narrow, width: narrow.width + 1 });
  if (wcB.getZoomFactor() >= 1) fail(`a real bounds change did not re-apply the zoom (factor ${wcB.getZoomFactor()})`);
  await regB.remove('paneB2');
  console.log('setBounds ok: equal bounds are a no-op, a changed width recomputes the zoom');

  // ── remove() after its window is destroyed, as at quit ──────────────────
  // A destroyed window throws on a read of contentView and does not close
  // the pages of the views it held. remove() must resolve, close the page,
  // and report no detach failure, since a destroyed window shows nothing.
  const detachErrs: string[] = [];
  const doomed = new BaseWindow({ width: 300, height: 200, show: false });
  const regX = new WebviewRegistry(doomed, rootView.webContents, { onError: (ev) => detachErrs.push(ev.message) });
  await regX.place('paneX', 'u1/64', DATA_URL, { x: 0, y: 0, width: 300, height: 200 });
  const wcX = regX.webContentsFor('paneX')!;
  doomed.destroy();
  await new Promise((r) => setTimeout(r, 200));
  if (wcX.isDestroyed()) fail('a destroyed window closed its view\'s page itself; remove() need not');
  await regX.remove('paneX'); // must resolve, never throw
  if (detachErrs.length) fail(`remove() after the window was destroyed reported: ${JSON.stringify(detachErrs)}`);
  if (!(await waitFor(() => wcX.isDestroyed(), 2000))) fail('remove() left the page of a view whose window was destroyed open');
  console.log('destroyed window ok: remove resolved quietly and closed the page');

  // ── remove() commits DOM storage before the renderer dies ───────────────
  // Chromium flushes localStorage lazily, so an abrupt close can drop a site's
  // unsubmitted draft. The claim is about bytes on disk, so this reads the
  // browser storage's own leveldb before and after.
  const lsPage = await startPage();
  const MARKER = 'GWFLUSHMARKER12345';
  const lsDir = path.join(
    profileDir,
    'Partitions',
    SESSION_PARTITION.replace(/^persist:/, ''),
    'Local Storage',
    'leveldb',
  );
  const markerOnDisk = (): boolean => {
    try {
      return fs
        .readdirSync(lsDir)
        .some((f) => fs.readFileSync(path.join(lsDir, f)).includes(MARKER));
    } catch {
      return false; // no leveldb yet is no marker
    }
  };
  const regS = new WebviewRegistry(win, rootView.webContents, {});
  await regS.place('paneS', 'u1/65', lsPage.url, { x: 0, y: 0, width: 400, height: 300 });
  const wcS = regS.webContentsFor('paneS')!;
  if (!(await waitFor(() => wcS.getURL() === lsPage.url, 6000))) fail('storage page never loaded');
  await wcS.executeJavaScript(`localStorage.setItem('gwdraft', ${JSON.stringify(MARKER)})`);
  // Chromium batches DOM-storage commits by seconds; nothing between the write
  // and the remove is slow enough for one, so the write is still in memory.
  if (markerOnDisk()) fail('precondition broke: Chromium committed the write before remove() flushed');
  await regS.remove('paneS');
  if (!markerOnDisk()) fail('remove() did not commit localStorage: the draft died with the view');
  lsPage.close();
  console.log('storage flush ok: the write was in memory, remove() put it on disk');

  // ── remove() cancels a pending settle timer ─────────────────────────────
  // The closure holds the view, and firing after close() would throw uncaught
  // in main. The cancel is invisible from outside, so this records every
  // FOCUS_SETTLE_MS timeout the registry arms and checks the pending one.
  const armedSettles: unknown[] = [];
  const clearedSettles: unknown[] = [];
  const realSetTimeout = globalThis.setTimeout;
  const realClearTimeout = globalThis.clearTimeout;
  (globalThis as { setTimeout: unknown }).setTimeout = (fn: () => void, ms?: number, ...rest: unknown[]) => {
    const t = (realSetTimeout as (...a: unknown[]) => unknown)(fn, ms, ...rest);
    if (ms === FOCUS_SETTLE_MS) armedSettles.push(t);
    return t;
  };
  (globalThis as { clearTimeout: unknown }).clearTimeout = (t: unknown) => {
    if (armedSettles.includes(t)) clearedSettles.push(t);
    return (realClearTimeout as (...a: unknown[]) => unknown)(t);
  };
  const cancelRecs: TraceEvent[] = [];
  const cancelled = () => cancelRecs.filter((r) => r.kind === 'keyboard').length;
  const regT = new WebviewRegistry(win, rootView.webContents, {}, undefined, (ev) => cancelRecs.push(ev));
  await regT.place('paneT', 'u1/66', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  await waitForFirstFrame(regT, 'paneT', 'settle cancel');
  await new Promise((r) => realSetTimeout(r, FOCUS_SETTLE_MS * 4));
  cancelRecs.length = 0;
  armedSettles.length = 0;
  const wcT = regT.webContentsFor('paneT')!;
  wcT.focus(); // a page grab: the guard waits, takes it back, then arms its confirmation
  if (!(await waitFor(() => cancelled() >= 1, 4000))) fail('paneT: the grab was never taken back');
  if (armedSettles.length === 0) fail('paneT: no settle timer was armed');
  const pending = armedSettles[armedSettles.length - 1];
  await regT.remove('paneT');
  (globalThis as { setTimeout: unknown }).setTimeout = realSetTimeout;
  (globalThis as { clearTimeout: unknown }).clearTimeout = realClearTimeout;
  if (!clearedSettles.includes(pending)) fail('remove() left the pending settle timer armed');
  await new Promise((r) => setTimeout(r, FOCUS_SETTLE_MS * 4));
  if (cancelled() !== 1) fail(`a removed pane's settle fired again (${cancelled()} records)`);
  console.log('settle cancel ok: the pending timer was cleared and never fired again');

  // ── F11 inside a live view toggles the host window ──────────────────────
  // window.ts owns F11 on the canvas, but a focused live view holds OS keyboard
  // focus, so the registry mirrors it. The host window is a stand-in, because
  // real fullscreen needs a window manager and there is none under xvfb. What
  // is pinned is the relay: the key reaches the window's own toggle.
  let fullScreen = false;
  const fsCalls: boolean[] = [];
  const fakeWin = {
    contentView: win.contentView,
    getContentBounds: () => win.getContentBounds(),
    isFullScreen: () => fullScreen,
    isFocused: () => win.isFocused(),
    on: () => {},
    setFullScreen: (v: boolean) => {
      fullScreen = v;
      fsCalls.push(v);
    },
  } as unknown as BaseWindow;
  const regK = new WebviewRegistry(fakeWin, rootView.webContents, {});
  await regK.place('paneK', 'u1/67', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  const wcK = regK.webContentsFor('paneK')!;
  wcK.focus();
  wcK.sendInputEvent({ type: 'keyDown', keyCode: 'F11' });
  wcK.sendInputEvent({ type: 'keyUp', keyCode: 'F11' });
  if (!(await waitFor(() => fsCalls.length >= 1, 4000))) fail('F11 in a live view never reached the window');
  if (fsCalls[0] !== true) fail('the first F11 did not enter fullscreen');
  wcK.sendInputEvent({ type: 'keyDown', keyCode: 'F11' });
  wcK.sendInputEvent({ type: 'keyUp', keyCode: 'F11' });
  if (!(await waitFor(() => fsCalls.length >= 2, 4000))) fail('the second F11 never reached the window');
  if (fsCalls[1] !== false) fail('F11 does not toggle: the second press did not leave fullscreen');
  await regK.remove('paneK');
  console.log('F11 relay ok: the key toggles the host window, both directions');

  // ── a same-document navigation is still a navigation ────────────────────
  // A hash change or a pushState fires did-navigate-in-page only, and both
  // change the tile's address, which is what the bar shows and what a freeze
  // persists, so both must emit.
  const inPageNavs: NavEvent[] = [];
  const navPage = await startPage();
  const regN = new WebviewRegistry(win, rootView.webContents, { onNav: (ev) => inPageNavs.push(ev) });
  await regN.place('paneN', 'u1/69', navPage.url, { x: 0, y: 0, width: 400, height: 300 });
  const wcN = regN.webContentsFor('paneN')!;
  if (!(await waitFor(() => wcN.getURL() === navPage.url, 6000))) fail('the nav page never loaded');
  inPageNavs.length = 0;
  await wcN.executeJavaScript('location.hash = "#deep"');
  if (!(await waitFor(() => inPageNavs.some((n) => n.url.endsWith('#deep')), 4000))) {
    fail('a hash navigation emitted no nav event');
  }
  await wcN.executeJavaScript('history.pushState({}, "", "/pushed")');
  if (!(await waitFor(() => inPageNavs.some((n) => n.url.endsWith('/pushed')), 4000))) {
    fail('a pushState emitted no nav event');
  }
  if (inPageNavs.some((n) => n.tileId !== 'u1/69')) fail('an in-page nav event carried the wrong tile');
  await regN.remove('paneN');
  navPage.close();
  console.log('in-page nav ok: a hash change and a pushState both report the new address');

  // ── the min-width zoom survives a navigation ────────────────────────────
  // Chromium resets zoomFactor across a navigation, so a narrow pane would
  // reflow to a cramped mobile layout unless did-finish-load re-applies it.
  const regZ = new WebviewRegistry(win, rootView.webContents, {});
  await regZ.place('paneZ', 'u1/71', DATA_URL, { x: 0, y: 0, width: 320, height: 300 });
  const wcZ = regZ.webContentsFor('paneZ')!;
  if (!(await waitFor(() => wcZ.getZoomFactor() < 1, 6000))) fail('the min-width zoom never applied');
  wcZ.setZoomFactor(1); // whatever the new document would start at
  await wcZ.loadURL('data:text/html,' + encodeURIComponent('<title>Second</title>second'));
  if (!(await waitFor(() => wcZ.getZoomFactor() < 1, 6000))) {
    fail(`a navigation dropped the min-width zoom (factor ${wcZ.getZoomFactor()})`);
  }
  await regZ.remove('paneZ');
  console.log('zoom re-apply ok: the composed factor is back after a navigation');

  // ── a view destroyed behind the registry is not a frozen mirror ────────
  // Its end is the one notice; the pump's ticks that follow find no entry and
  // say nothing, so the notice row does not read "mirror capture failing" for a
  // page that closed itself.
  const capErrs: ErrorEvent[] = [];
  const regM = new WebviewRegistry(win, rootView.webContents, { onError: (ev) => capErrs.push(ev) });
  await regM.place('paneM', 'u1/72', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  await waitForFirstFrame(regM, 'paneM', 'mirror scenario');
  regM.webContentsFor('paneM')!.close(); // destroyed behind the registry's back
  await new Promise((r) => setTimeout(r, 300));
  for (let i = 0; i < 3; i++) {
    if ((await regM.capture('paneM')) !== '') fail('a capture of a destroyed view returned a frame');
  }
  if (capErrs.some((e) => e.message.includes('mirror capture'))) {
    fail(`a destroyed view was reported as a frozen mirror: ${JSON.stringify(capErrs)}`);
  }
  await regM.remove('paneM');
  console.log('destroyed mirror ok: no capture streak for a view that ended');

  // ── a tick inside a main-frame navigation is not an attempt ─────────────
  // Between the old document's surface going away and the new one's first
  // frame there is nothing to read, and capturePage rejects there
  // (UnknownVizError on the Linux dev box). That is a page loading, not a
  // frozen mirror, so the tick is skipped: the mirror keeps its last capture and
  // nothing is reported.
  const navPage2 = await startPage();
  const gapErrs: string[] = [];
  const regGap = new WebviewRegistry(win, rootView.webContents, { onError: (ev) => gapErrs.push(ev.message) });
  await regGap.place('paneGap', 'u1/77', navPage2.url, { x: 0, y: 0, width: 400, height: 300 });
  await waitForFirstFrame(regGap, 'paneGap', 'nav-gap scenario');
  const wcGap = regGap.webContentsFor('paneGap')!;
  const started = new Promise<void>((r) => {
    wcGap.once('did-start-navigation', () => r());
  });
  const finished = loadFinished(wcGap, 'the slow page');
  void wcGap.loadURL(navPage2.slowUrl);
  await started;
  // The old document still has a surface here, so a capture would succeed and
  // land a frame the pane is no longer showing; later in the same gap it
  // rejects. Neither is an attempt.
  const during = await regGap.capture('paneGap');
  if (during !== '') fail(`a mirror tick inside a navigation captured ${during.length} base64 chars`);
  if (gapErrs.length !== 0) fail(`a skipped tick reported: ${JSON.stringify(gapErrs)}`);
  await finished;
  let after = '';
  const afterDeadline = Date.now() + FRAME_BUDGET_MS;
  while (Date.now() < afterDeadline && !after) {
    after = await regGap.capture('paneGap');
    if (!after) await new Promise((r) => setTimeout(r, 100));
  }
  if (!after) fail(`the mirror never captured again after the navigation (errors: ${JSON.stringify(gapErrs)})`);
  if (gapErrs.length !== 0) fail(`the navigation left a notice behind: ${JSON.stringify(gapErrs)}`);
  await regGap.remove('paneGap');
  navPage2.close();
  console.log('nav-gap ok: a tick inside a navigation is skipped, and the mirror comes back after it');

  // ── a crashed renderer retires its view, and the pane can go live again ─
  // A dead renderer leaves a blank view, so it is gone by the same path as a
  // page that closed itself: the entry goes, the renderer is told by the gen it
  // placed, the webContents is closed, and one notice, naming the page, says
  // why. A new place on the pane is a live view again.
  // webviews.test.ts owns the registry's capture-streak wiring.
  const crashErrs: ErrorEvent[] = [];
  const crashGone: string[] = [];
  const regCrash = new WebviewRegistry(win, rootView.webContents, {
    onError: (ev) => crashErrs.push(ev),
    onViewGone: (ev) => crashGone.push(`${ev.paneId} ${ev.tileId} ${ev.gen}`),
  });
  await regCrash.place('paneCrash', 'u1/75', DATA_URL, { x: 0, y: 0, width: 400, height: 300 }, 0, '', false, 5);
  await waitForFirstFrame(regCrash, 'paneCrash', 'crash scenario');
  const wcCrash = regCrash.webContentsFor('paneCrash')!;
  wcCrash.forcefullyCrashRenderer();
  const crashBy = Date.now() + LOAD_BUDGET_MS;
  while (crashGone.length === 0 && Date.now() < crashBy) await new Promise((r) => setTimeout(r, 50));
  if (JSON.stringify(crashGone) !== JSON.stringify(['paneCrash u1/75 5'])) {
    fail(`a crashed view's end was not announced once with its gen: ${JSON.stringify(crashGone)}`);
  }
  if (regCrash.has('paneCrash')) fail('the entry outlived its crashed renderer');
  if (!(await waitFor(() => wcCrash.isDestroyed(), 3000))) fail('the crashed webContents was left open');
  const crashSaid = crashErrs.map((e) => `${e.severity}: ${e.message}`);
  if (crashSaid.length !== 1 || !crashSaid[0].startsWith('error: page crashed')) {
    fail(`want the one notice that the page crashed, got ${JSON.stringify(crashSaid)}`);
  }
  // getURL() is read on a webContents whose renderer just died.
  if (!crashSaid[0].includes('data:text/html')) fail(`the crash notice does not name the page: ${crashSaid[0]}`);
  await regCrash.place('paneCrash', 'u1/75', DATA_URL, { x: 0, y: 0, width: 400, height: 300 }, 0, '', false, 6);
  await waitForFirstFrame(regCrash, 'paneCrash', 'crash recovery');
  if (crashErrs.length !== 1) fail(`the new view raised notices: ${JSON.stringify(crashErrs)}`);
  await regCrash.remove('paneCrash');
  console.log('crash ok: the view retired with its gen, the webContents closed, one notice, and a new place is live');

  // ── Freeze Page appears on every live view ─────────────────────────────
  // An ephemeral visit freezes like a placed tile, so the registry takes no
  // input that could withhold the item. The menu is popped through a stand-in,
  // because a native popup under xvfb cannot be read.
  const menuCtor = Menu as unknown as {
    buildFromTemplate: (t: { label?: string }[]) => { popup: (o?: unknown) => void };
  };
  const realBuildMenu = menuCtor.buildFromTemplate;
  let popped: { label?: string }[] = [];
  menuCtor.buildFromTemplate = (t) => {
    popped = t;
    return { popup: () => {} };
  };
  const regMenu = new WebviewRegistry(win, rootView.webContents, {});
  await regMenu.place('paneM', 'u1/73', DATA_URL, { x: 0, y: 0, width: 400, height: 300 });
  regMenu.showMenu('paneM');
  const menuItems = popped.map((i) => i.label).filter(Boolean);
  menuCtor.buildFromTemplate = realBuildMenu;
  if (!menuItems.includes('Freeze Page')) fail(`a live view did not offer Freeze Page: ${menuItems.join(',')}`);
  await regMenu.remove('paneM');
  console.log('freeze ok: every live view offers Freeze Page');

  // ── removeAll clears every pane, and a dead view does not stop it ─────
  // The before-quit flush in index.ts is its only caller, so nothing else
  // reaches it. It runs while Chromium is already tearing windows down, where
  // a view can be gone before its turn: one rejection there would skip the
  // localStorage flush for every other pane and leave the quit to its
  // watchdog.
  const quitErrs: string[] = [];
  const regQ = new WebviewRegistry(win, rootView.webContents, { onError: (ev) => quitErrs.push(ev.message) });
  const quitPanes = ['paneQ1', 'paneQ2', 'paneQ3'];
  for (let i = 0; i < quitPanes.length; i++) {
    await regQ.place(quitPanes[i], `u1/8${i}`, DATA_URL, { x: i * 200, y: 0, width: 200, height: 150 });
  }
  const quitWcs = quitPanes.map((id) => regQ.webContentsFor(id)!);
  quitWcs[1].close(); // destroyed behind the registry's back, as a quit does
  if (!(await waitFor(() => quitWcs[1].isDestroyed(), 4000))) fail('paneQ2: the view never died');
  let quitRejection = '';
  await regQ.removeAll().catch((err) => {
    quitRejection = String(err);
  });
  if (quitRejection) fail(`removeAll rejected on a dead view: ${quitRejection}`);
  if (regQ.paneIds().length !== 0) fail(`removeAll left ${JSON.stringify(regQ.paneIds())} registered`);
  for (let i = 0; i < quitWcs.length; i++) {
    if (!(await waitFor(() => quitWcs[i].isDestroyed(), 4000))) {
      fail(`removeAll left ${quitPanes[i]}'s view alive: its teardown never ran`);
    }
  }
  // The view ended before its turn, so its entry retired with the one notice
  // and removeAll found nothing of it left to close.
  if (quitErrs.filter((m) => m.includes('closed itself')).length !== 1) {
    fail(`removeAll hid or repeated the dead view's report (errors: ${JSON.stringify(quitErrs)})`);
  }
  await regQ.removeAll(); // an empty registry resolves rather than throwing
  console.log('removeAll ok: every pane torn down, a dead view neither rejected nor silenced');

  // ── a look's picture is the window as the user sees it ─────────────────
  // The root page with the view over it at its bounds, the box's strips and a
  // mask over both, at the size asked; a parked view is not drawn. The page
  // reads the colours back, so the bitmap's channel order is the platform's.
  await rootView.webContents.loadURL('data:text/html,' + encodeURIComponent('<body style="margin:0;background:#00ff00"></body>'));
  const regPic = new WebviewRegistry(win, rootView.webContents);
  await regPic.place('panePic', 'u1/90', DATA_URL, { x: 200, y: 100, width: 200, height: 150 });
  await waitForFirstFrame(regPic, 'panePic', 'picture scenario');
  await regPic.place('panePicParked', 'u1/91', DATA_URL, { x: 0, y: 400, width: 100, height: 100 }, 0, '', true);
  await loadFinished(regPic.webContentsFor('panePicParked')!, 'the parked view');
  const [cw, ch] = win.getContentSize();
  const shot = await regPic.picture(
    { width: Math.round(cw / 2), height: Math.round(ch / 2), quality: 90, masks: [{ x: 0, y: 250, width: 100, height: 100 }], mask: '#000000' },
    { rects: [{ x: 0, y: 0, width: cw, height: 8 }], color: '#ff8c1a' },
  );
  if (shot.unpainted.length !== 0) fail(`a view on screen gave no picture: ${JSON.stringify(shot.unpainted)}`);
  const read = (x: number, y: number): Promise<number[]> =>
    rootView.webContents.executeJavaScript(`new Promise((done) => {
      const img = new Image();
      img.onload = () => {
        const c = document.createElement('canvas');
        c.width = img.width; c.height = img.height;
        const g = c.getContext('2d');
        g.drawImage(img, 0, 0);
        done([img.width, img.height, ...g.getImageData(${x / 2}, ${y / 2}, 1, 1).data]);
      };
      img.src = 'data:image/jpeg;base64,${shot.jpegBase64}';
    })`);
  const near = (got: number[], want: number[]) => want.every((v, i) => Math.abs(got[i + 2] - v) < 40);
  for (const [what, x, y, want] of [
    ['the root page', 100, 100, [0, 255, 0]],
    ['the view', 300, 175, [0xc0, 0x39, 0x2b]],
    ['the strip', 300, 2, [0xff, 0x8c, 0x1a]],
    ['the mask', 50, 300, [0, 0, 0]],
    ['the root under the parked view', 50, 450, [0, 255, 0]],
  ] as [string, number, number, number[]][]) {
    const got = await read(x, y);
    if (got[0] !== Math.round(cw / 2) || got[1] !== Math.round(ch / 2)) fail(`the picture is ${got[0]}×${got[1]}, not the size asked`);
    if (!near(got, want)) fail(`${what} reads ${JSON.stringify(got.slice(2))} in the picture, want ${JSON.stringify(want)}`);
  }
  await regPic.removeAll();
  console.log('picture ok: the root, the view at its bounds, the strip and the mask, at the size asked, a parked view not drawn');

  // ── an agent's pointer and keys reach the page, heard as the agent's ─────
  // input-event fires within sendInputEvent, so main tells its own injection
  // from a hand's press; the page gets the events at the point aimed, and
  // keys type into its focused field, Enter submitting its form.
  const agentPresses: ViewPress[] = [];
  const regAg = new WebviewRegistry(win, rootView.webContents, { onPress: (p) => agentPresses.push(p) });
  const FORM_URL =
    'data:text/html,' +
    encodeURIComponent(`<body style="margin:0;height:3000px"><form id="f" onsubmit="window.__gwSubmits++;return false">
      <input id="i" style="position:absolute;left:10px;top:10px;width:200px"></form><script>
      window.__gwSubmits = 0; window.__gwLog = [];
      for (const t of ['mousedown', 'mouseup']) document.addEventListener(t, (e) => window.__gwLog.push(t + ' ' + e.clientX + ',' + e.clientY));
      </script></body>`);
  await regAg.place('paneAg', 'u1/92', FORM_URL, { x: 100, y: 50, width: 400, height: 300 });
  await waitForFirstFrame(regAg, 'paneAg', 'agent input scenario');
  const wcAg = regAg.webContentsFor('paneAg')!;
  const zoom = wcAg.getZoomFactor();
  const agAt = { paneId: 'paneAg', x: 150, y: 70, button: 0, buttons: 1, modifiers: [] };
  if (regAg.agentPointer({ ...agAt, kind: 'down' }) !== '' || regAg.agentPointer({ ...agAt, kind: 'up', buttons: 0 }) !== '') {
    fail("an agent's press on a page on screen was refused");
  }
  const agWant = `${Math.round(50 / zoom)},${Math.round(20 / zoom)}`;
  for (const by = Date.now() + 3000; Date.now() < by; ) {
    if (((await wcAg.executeJavaScript('window.__gwLog.length')) as number) >= 2) break;
    await new Promise((r) => setTimeout(r, 50));
  }
  const agLog = (await wcAg.executeJavaScript('window.__gwLog.splice(0)')) as string[];
  if (JSON.stringify(agLog) !== JSON.stringify([`mousedown ${agWant}`, `mouseup ${agWant}`])) fail(`the page did not get the agent's press at its point: ${JSON.stringify(agLog)}`);
  if (agentPresses.length !== 1 || !agentPresses[0].agent) fail(`main did not hear the agent's press as the agent's: ${JSON.stringify(agentPresses)}`);
  wcAg.sendInputEvent({ type: 'mouseDown', x: 60, y: 30, button: 'left', clickCount: 1 });
  wcAg.sendInputEvent({ type: 'mouseUp', x: 60, y: 30, button: 'left', clickCount: 1 });
  if ((agentPresses.length as number) !== 2 || agentPresses[1].agent !== undefined) fail(`a hand's press was heard as the agent's: ${JSON.stringify(agentPresses)}`);
  // The hand's press lands off the field and blurs it whenever it reaches the
  // page, and input events and executeJavaScript ride separate channels, so
  // the field is focused by the agent's own press once the hand's has landed.
  for (const by = Date.now() + 3000; Date.now() < by; ) {
    if (((await wcAg.executeJavaScript('window.__gwLog.length')) as number) >= 2) break;
    await new Promise((r) => setTimeout(r, 50));
  }
  const onField = { ...agAt, x: 100 + Math.round(50 * zoom), y: 50 + Math.round(20 * zoom) };
  if (regAg.agentPointer({ ...onField, kind: 'down' }) !== '' || regAg.agentPointer({ ...onField, kind: 'up', buttons: 0 }) !== '') {
    fail("an agent's press on the page's field was refused");
  }
  regAg.setKeyboard('paneAg');
  const keys = [...'ab'].map((ch) => ({ key: ch, modifiers: [], typed: ch })).concat([{ key: 'Enter', modifiers: [], typed: '' }]);
  if (regAg.agentKeys({ paneId: 'paneAg', keys }) !== '') fail("an agent's keys on the keyboard's page were refused");
  let typed = { value: '', submits: 0 };
  for (const by = Date.now() + 3000; Date.now() < by && typed.submits === 0; ) {
    typed = (await wcAg.executeJavaScript("({ value: document.getElementById('i').value, submits: window.__gwSubmits })")) as typeof typed;
    await new Promise((r) => setTimeout(r, 50));
  }
  if (typed.value !== 'ab' || typed.submits !== 1) {
    const page = await wcAg.executeJavaScript('[document.hasFocus(), document.activeElement && document.activeElement.id, window.__gwLog]');
    fail(`the agent's keys did not type and submit: ${JSON.stringify(typed)}; window focused ${win.isFocused()}, view focused ${wcAg.isFocused()}, page [hasFocus, activeElement, log] ${JSON.stringify(page)}`);
  }
  if (regAg.agentPointer({ ...agAt, kind: 'wheel', dy: 300 }) !== '') fail("an agent's wheel on a page on screen was refused");
  let scrolled = 0;
  for (const by = Date.now() + 3000; Date.now() < by && scrolled === 0; ) {
    scrolled = (await wcAg.executeJavaScript('window.scrollY')) as number;
    await new Promise((r) => setTimeout(r, 50));
  }
  if (scrolled <= 0) fail("an agent's wheel down did not scroll the page down");
  await regAg.removeAll();
  console.log("agent input ok: its press at the point aimed, heard as the agent's, a hand's not; its keys typed and Enter submitted; its wheel scrolled");

  console.log('HARNESS PASS');
  app.exit(0);
});
