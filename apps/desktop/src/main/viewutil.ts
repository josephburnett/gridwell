import { type Bounds, type ForwardedRightdown, type PointerReport, type ScreenPoint, type ViewPress } from './ipc';

// The decisions a live url view obeys, apart from webviews.ts so they run under
// `node --test` with no Electron import.

// The one Electron partition, the browser's cookies and storage, for every
// live url tile, so a login made in one holds in all. `persist:` keeps it on disk.
export const SESSION_PARTITION = 'persist:gridwell';

// 'openExternal' is Chromium handing a non-web protocol such as mailto: to the
// OS default browser. Nothing else is denied.
export function allowPermission(permission: string): boolean {
  return permission !== 'openExternal';
}

// The address itself when it is http(s), else null: a non-web protocol would
// reach the OS handler allowPermission keeps every page from. A denied popup
// opens below and the open-outside verb opens only what this passes.
export function webUrl(target: string): string | null {
  return /^https?:\/\//i.test(target) ? target : null;
}

// Whether target is a page of the client served at origin. The root window
// shows nothing else, because main trusts its page with window.gridwell. An
// opaque origin (data:, file:) is no one's.
function clientPage(target: string, origin: string): boolean {
  try {
    const o = new URL(target).origin;
    return o !== 'null' && o === origin;
  } catch {
    return false;
  }
}

// Whether the root window may go where a navigation leads: a subframe's leaves
// the page in place.
export function rootNavAllowed(url: string, isMainFrame: boolean, origin: string): boolean {
  return !isMainFrame || clientPage(url, origin);
}

// Who may send on a channel: the root window's page for the canvas's verbs
// (ipc.ts CH), a live url view for its preload's (VIEW).
export type IpcSender = 'root' | 'view';

interface SenderFacts {
  // The root window's webContents, from its main frame.
  rootMainFrame: boolean;
  // The sending frame's address.
  url: string;
  // A webContents the registry holds as a live url view.
  liveView: boolean;
}

// Why a sender may not send on a channel of who, or null when it may.
export function ipcRefusal(who: IpcSender, s: SenderFacts, origin: string): string | null {
  if (who === 'view') return s.liveView ? null : 'the sender is no live url view';
  if (!s.rootMainFrame) return "the sender is not the root window's main frame";
  return clientPage(s.url, origin) ? null : "the root window is not on the client's page";
}

// Strips `Electron/<ver>` and `<AppName>/<ver>`, so a site that gates on an
// unknown browser sees plain Chrome.
export function sanitizeUserAgent(ua: string, appName: string): string {
  let out = ua.replace(/\sElectron\/\S+/g, '');
  if (appName) {
    const esc = appName.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    out = out.replace(new RegExp(`\\s${esc}\\/\\S+`, 'g'), '');
  }
  return out.replace(/\s+/g, ' ').trim();
}

// roundBounds has a 1px floor because some platforms reject a 0-sized view.
export function roundBounds(b: Bounds): Bounds {
  return {
    x: Math.round(b.x),
    y: Math.round(b.y),
    width: Math.max(1, Math.round(b.width)),
    height: Math.max(1, Math.round(b.height)),
  };
}

// boundsEqual lets the registry skip a redundant setBounds each draw.
export function boundsEqual(a: Bounds, b: Bounds): boolean {
  return a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height;
}

// A copy of the chord's key set, owned by the Key* constants in
// client/contentzoom: a live view holds OS keyboard focus, so main recognizes
// the chord here before forwarding it, and Go and TypeScript share no source.
// Diverge and the two focus states zoom differently; the drift lint in
// gesture-threshold.test.ts pins this copy.
export function zoomChordKey(input: { key: string; control?: boolean; meta?: boolean }): string {
  if (!input.control && !input.meta) return '';
  switch (input.key) {
    case '+':
    case '=':
    case '-':
    case '0':
      return input.key;
  }
  return '';
}

// Far enough off any display that a parked view is invisible. Parking rather
// than destroying keeps the page running.
export const PARK_COORD = -100000;

// Where a hidden view goes so canvas overlays can paint over it. Size is kept,
// so un-parking is only a move.
export function parkedBounds(width: number, height: number): Bounds {
  return { x: PARK_COORD, y: PARK_COORD, width, height };
}

// The narrowest layout width in CSS px a live url view renders at; below it the
// page zooms to fit rather than reflowing to a cramped semi-mobile layout.
export const URL_MIN_LAYOUT_WIDTH = 800;

// A WebContentsView cannot render wider than its bounds and be clipped, so
// scaling the page to fit is the closest thing to a min width.
export function minWidthZoomFactor(width: number, minWidth: number): number {
  return width >= minWidth ? 1 : Math.max(0.25, width / minWidth);
}

// Chromium's pageState is dropped, so the blob stays small and stable.
interface UrlHistory {
  index: number;
  entries: { url: string; title: string }[];
}

// The newest entries ending at the active index survive a cap.
const URL_HISTORY_CAP = 50;

// '' for a single entry, which a plain loadURL restores identically.
export function serializeHistory(
  entries: { url: string; title: string }[],
  index: number,
  cap: number = URL_HISTORY_CAP,
): string {
  if (entries.length < 2) return '';
  let es = entries.map((e) => ({ url: e.url, title: e.title }));
  let idx = Math.min(Math.max(index, 0), es.length - 1);
  if (es.length > cap) {
    const start = Math.max(0, idx - cap + 1);
    es = es.slice(start, start + cap);
    idx = idx - start;
  }
  return JSON.stringify({ index: idx, entries: es });
}

// Restore the persisted back-stack, or plain-load the address. The user can
// edit the address while only the freeze writeback touches the stack, so the
// address wins a disagreement.
export function reviveNavigation(
  url: string,
  history: string | undefined,
): { kind: 'restore'; history: UrlHistory } | { kind: 'load' } {
  const h = parseHistory(history);
  if (!h) return { kind: 'load' };
  if (url !== '' && h.entries[h.index].url !== url) return { kind: 'load' };
  return { kind: 'restore', history: h };
}

// The notice for a back-stack Chromium refused: the pane and the reason it gave.
export function restoreRefusedMessage(paneId: string, err: unknown): string {
  const reason = (err instanceof Error ? err.message : String(err)) || 'no reason given';
  return `pane ${paneId}: stored back-stack refused (${reason}); the page did not load`;
}

// Whether a rejected restore is Chromium refusing the stored back-stack, the
// one case restoreRefusedMessage reports. A restore cut short is not: its view
// was closed or superseded under it (viewLive false), which rejects with the
// same ERR_FAILED a refusal does, or a newer navigation aborted it.
export function restoreRefused(viewLive: boolean, err: unknown): boolean {
  if (!viewLive) return false;
  const code = /\((-\d+)\)/.exec(err instanceof Error ? err.message : String(err));
  return !code || Number(code[1]) !== ERR_ABORTED;
}

// null for a corrupt blob, which then falls back to a plain loadURL.
export function parseHistory(json: string | undefined): UrlHistory | null {
  if (!json) return null;
  try {
    const h = JSON.parse(json) as UrlHistory;
    if (!Array.isArray(h.entries) || h.entries.length === 0) return null;
    if (!h.entries.every((e) => typeof e.url === 'string' && e.url !== '')) return null;
    const index = Math.min(Math.max(Number(h.index) || 0, 0), h.entries.length - 1);
    return { index, entries: h.entries.map((e) => ({ url: e.url, title: String(e.title ?? '') })) };
  } catch {
    return null;
  }
}

// Two independent facts multiplied, clamped to Chromium's zoom floor.
export function composeZoom(minWidthZoom: number, userZoom: number): number {
  const u = userZoom > 0 ? userZoom : 1;
  return Math.max(0.25, minWidthZoom * u);
}

// How far in CSS px a right-button press must move to become a pane gesture. It
// mirrors gesture.DragThreshold in client/gesture/release.go so the two feel identical.
export const RIGHT_DRAG_THRESHOLD = 4;

// The minimum hold in ms before a distance-exceeding move counts as a gesture,
// so a trackpad tap that drifts is still a click. Mirrored in
// urlview-preload.ts, which cannot import; gesture-threshold.test.ts lints it.
export const RIGHT_DRAG_TIME_MS = 200;

// The distance in CSS px past which the time gate does not apply, so a fast
// flick is a gesture and not a click.
const RIGHT_DRAG_FAR_THRESHOLD = 24;

// A press over a live url view arrives in screen coordinates, and the window's
// content bounds are what put it in the renderer's canvas pixels, which are 1:1
// with them.
export function toContentPoint(
  win: { getContentBounds(): { x: number; y: number } },
  p: ScreenPoint,
): ForwardedRightdown {
  const cb = win.getContentBounds();
  return { x: p.sx - cb.x, y: p.sy - cb.y };
}

// screenPointOf is a page's word of a point, which any page can send, as a
// ScreenPoint, or undefined when it is not two finite numbers.
export function screenPointOf(a: unknown): ScreenPoint | undefined {
  const p = a as Partial<ScreenPoint> | null | undefined;
  return Number.isFinite(p?.sx) && Number.isFinite(p?.sy) ? { sx: p!.sx!, sy: p!.sy! } : undefined;
}

const DOM_BUTTON: Record<string, number> = { left: 0, middle: 1, right: 2 };

// MouseEvent.buttons bit of each button an InputEvent names, and of each
// modifier that says one is held (Electron's InputEvent.modifiers).
const BUTTON_BIT: Record<string, number> = { left: 1, right: 2, middle: 4 };
const HELD_BIT: Record<string, number> = { leftbuttondown: 1, rightbuttondown: 2, middlebuttondown: 4 };

// A view's input event, as main reads its pointer.
type MouseInput = { type: string; button?: string; globalX?: number; globalY?: number; modifiers?: string[] };

// Every button's bit: a button an event does not speak of counts as held,
// since unknown is not up (client/gesture.RecoverReport).
const ALL_HELD = 7;

// What a move or an entry says is held by the button it names: Blink names
// the first of left, middle and right that is down, so a button after it is
// unknown, and none says none is.
const MOVE_HELD: Record<string, number> = { none: 0, left: 7, middle: 6, right: 2 };

// heldButtons is MouseEvent.buttons after a view's mouse input event, or
// undefined when it says nothing of any button. Electron 44 sends no
// modifiers for a mouse event on Linux (measured); where it does they name
// every button. Otherwise a press says only that its own button is down and
// a release only that its own is up.
function heldButtons(ie: MouseInput): number | undefined {
  const own = BUTTON_BIT[ie.button ?? ''];
  if (ie.modifiers?.length) {
    let held = 0;
    for (const m of ie.modifiers) held |= HELD_BIT[m.toLowerCase()] ?? 0;
    if (own === undefined) return held;
    return ie.type === 'mouseUp' ? held & ~own : ie.type === 'mouseDown' ? held | own : held;
  }
  if (ie.type === 'mouseMove' || ie.type === 'mouseEnter') return MOVE_HELD[ie.button ?? ''];
  if (own === undefined) return undefined;
  return ie.type === 'mouseUp' ? ALL_HELD & ~own : ALL_HELD;
}

// The input events that say where the pointer is and what it holds: a leave
// is not one, since a view parked under a still pointer says it too.
const POINTER_INPUT = new Set(['mouseMove', 'mouseEnter', 'mouseDown', 'mouseUp']);

// pointerReport is a view's input event as the pointer it reports, or null
// for any other event.
export function pointerReport(win: { getContentBounds(): { x: number; y: number } }, ie: MouseInput): PointerReport | null {
  if (!POINTER_INPUT.has(ie.type)) return null;
  const buttons = heldButtons(ie);
  return { ...toContentPoint(win, { sx: ie.globalX ?? 0, sy: ie.globalY ?? 0 }), ...(buttons === undefined ? {} : { buttons }) };
}

// viewPress is a live view's input event as a press on paneId, or null. Main
// hears a press in every frame before the page can cancel it; a touch's event
// carries no point, so it lands as a left press on the pane alone.
export function viewPress(
  win: { getContentBounds(): { x: number; y: number } },
  paneId: string,
  ie: MouseInput,
): ViewPress | null {
  if (ie.type === 'touchStart') return { paneId, button: 0 };
  const button = DOM_BUTTON[ie.button ?? ''];
  if (ie.type !== 'mouseDown' || button === undefined) return null;
  return { paneId, button, ...pointerReport(win, ie) };
}

// framePress is a press a frame's preload heard (VIEW.press) as a press on
// paneId, or null when it is not one or input-event heard it already. The
// view's input-event hears only the main frame's widget: a frame in another
// process than its parent, a cross-site iframe or the PDF viewer, has a widget
// of its own. processes is the render process of each frame from the sender up
// to the main frame. Any page can send, so only a button and a finite point make a press.
export function framePress(
  win: { getContentBounds(): { x: number; y: number } },
  paneId: string,
  processes: number[],
  a: unknown,
): ViewPress | null {
  if (processes.every((p) => p === processes[0])) return null;
  const p = a as { button?: unknown; sx?: unknown; sy?: unknown } | null | undefined;
  const button = p?.button;
  if (button !== 0 && button !== 1 && button !== 2) return null;
  const at = screenPointOf(p);
  if (!at) return p?.sx === undefined && p?.sy === undefined && button === 0 ? { paneId, button } : null;
  return { paneId, button, ...toContentPoint(win, at) };
}

// classifyRightPress returns true for a drag. urlview-preload.ts inlines the
// same logic because it cannot import.
export function classifyRightPress(
  dx: number,
  dy: number,
  durationMs: number,
  distThreshold: number = RIGHT_DRAG_THRESHOLD,
  timeThresholdMs: number = RIGHT_DRAG_TIME_MS,
  farThreshold: number = RIGHT_DRAG_FAR_THRESHOLD,
): boolean {
  const d2 = dx * dx + dy * dy;
  if (d2 > farThreshold * farThreshold) return true;
  return d2 > distThreshold * distThreshold && durationMs >= timeThresholdMs;
}

// Chromium's code for a cancelled or superseded navigation. did-fail-load fires
// for it during ordinary browsing, so it must never surface.
const ERR_ABORTED = -3;

// Whether a `did-fail-load` is a failure the user must see; a subframe failure
// is not the page failing.
export function shouldSurfaceFailLoad(errorCode: number, isMainFrame: boolean): boolean {
  return isMainFrame && errorCode !== ERR_ABORTED;
}

// The url is in the notice so the user knows which tile it is about.
export function failLoadMessage(validatedURL: string, errorDescription: string, errorCode: number): string {
  const reason = errorDescription || `error ${errorCode}`;
  return `page failed to load (${reason}): ${validatedURL}`;
}

// The url may be unreadable after a crash, and is then omitted.
export function renderProcessGoneMessage(url: string, reason: string): string {
  return url ? `page crashed (${reason}): ${url}` : `page crashed (${reason})`;
}

// A page that closed itself ended its view, which is not a crash: the pane
// shows the tile's frozen preview again.
export function pageClosedMessage(url: string): string {
  return url ? `the page closed itself: ${url}` : 'the page closed itself';
}

// null below warning (levels run 0 to 3). The wasm client's own console is
// invisible outside devtools, so forwarding keeps the failure in the log.
export function rendererLogLine(level: number, message: string): string | null {
  if (level < 2) return null;
  return `[renderer:${level === 2 ? 'warning' : 'error'}] ${message}`;
}
