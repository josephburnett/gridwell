// What the native layer says in the trace. webviews.ts and window.ts are glue
// over Electron events, and a record built inline there is a record no test
// reads, so every one of them is built here. trace.ts owns the line.

import type { MirrorTally } from './capture';
import type { Bounds } from './ipc';
import type { TraceEvent } from './trace';
import { webUrl } from './viewutil';

// One src per owner, as the node's emitters do: the dump is read by grepping
// these. The registry's notices carry VIEW too, under the origin prefix a
// record carries as its own field, so a dump and the notice row name it alike.
export const VIEW = 'webview';
const WINDOW = 'window';
const MENU = 'contextmenu';

// kv names the pane, because the registry keys everything by it and a dump is
// read one pane at a time. msg carries what the pane was showing, which no kv
// repeats.
function view(kind: string, paneId: string, msg: string, extra?: Record<string, string>): TraceEvent {
  return { src: VIEW, kind, msg, kv: { view: paneId, ...extra } };
}

export function viewCreated(paneId: string, tileId: string, url: string): TraceEvent {
  return view('create', paneId, url, { tile: tileId });
}

// The view's mirror frames since it opened, as an end record carries them.
function mirrored(t: MirrorTally): Record<string, string> {
  return { mirror_frames: String(t.frames), mirror_ms: t.ms.toFixed(1), mirror_max_ms: t.maxMs.toFixed(1), mirror_bytes: String(t.bytes) };
}

// frame is the size of the preview taken as the view closed, '0' when none
// was, which is when the tile keeps its old preview.
export function viewDestroyed(paneId: string, tileId: string, url: string, jpegBase64: string, m: MirrorTally): TraceEvent {
  return view('destroy', paneId, url, { tile: tileId, frame: String(Buffer.byteLength(jpegBase64, 'base64')), ...mirrored(m) });
}

// A view whose webContents ended outside remove(). reason is Chromium's
// render-process-gone reason, or 'closed' for a page that closed itself.
export function viewGone(paneId: string, tileId: string, url: string, reason: string, m: MirrorTally): TraceEvent {
  return view('gone', paneId, url, { tile: tileId, reason, ...mirrored(m) });
}

// How a new view got its page: 'restore' is its saved back-stack, 'load' the
// tile's address alone (viewutil.reviveNavigation decides). msg is the address.
export function viewRevived(paneId: string, tileId: string, how: 'restore' | 'load', url: string): TraceEvent {
  return view('revive', paneId, url, { tile: tileId, how });
}

// A same-document navigation that moved the address (a hash, a pushState),
// which fires no nav-start or nav-done.
export function viewNavInPage(paneId: string, tileId: string, url: string): TraceEvent {
  return view('nav-page', paneId, url, { tile: tileId });
}

// An address as a record carries it: whole when http(s), else only its
// scheme, since a data: or javascript: address is page content.
function shownAddress(url: string): string {
  return webUrl(url) ?? /^[a-z][a-z0-9+.-]*:/i.exec(url)?.[0] ?? '';
}

// A window.open or target=_blank, which never opens a window: below is whether
// it became a split below, and a webContents that is no live view (the
// canvas) names no pane. msg is the address the page asked for.
export function viewOpenRequested(paneId: string | undefined, url: string, below: boolean): TraceEvent {
  return { src: VIEW, kind: 'open', msg: shownAddress(url), kv: { ...(paneId ? { view: paneId } : {}), below: String(below) } };
}

// A page's permission request and viewutil.allowPermission's verdict, so a
// site that "cannot use the camera" reads as the deny it was. It names no pane:
// the handler is the session's, which every view shares.
export function permissionDecided(permission: string, allowed: boolean): TraceEvent {
  return { src: VIEW, kind: 'permission', msg: permission, kv: { permission, allowed: String(allowed) } };
}

// A view handed to another pane with its page, which is neither a create nor
// a destroy: a dump reading one pane follows it by kv.from.
export function viewMoved(fromPaneId: string, toPaneId: string, tileId: string): TraceEvent {
  return view('move', toPaneId, tileId, { from: fromPaneId });
}

export function viewBounds(paneId: string, tileId: string, b: Bounds): TraceEvent {
  return view('bounds', paneId, tileId, {
    x: String(b.x),
    y: String(b.y),
    w: String(b.width),
    h: String(b.height),
  });
}

// Hidden is parked off screen rather than destroyed, so the two read as one
// pair of kinds and a dump shows which preview the pane was wearing.
export function viewShown(paneId: string, tileId: string, hidden: boolean): TraceEvent {
  return view(hidden ? 'hide' : 'show', paneId, tileId);
}

// The frame a park asked for, ms after the hide: how long the pane drew an
// older preview where the view had been.
export function viewParkFrame(paneId: string, tileId: string, ms: number): TraceEvent {
  return view('park-frame', paneId, tileId, { ms: String(ms) });
}

// A right-drag forwarded from a live view (forwardeddrag.ts): when main starts
// following it, when the view says the pointer left it and main starts reading
// the cursor (blind), and how it ended, with the moves the view told and the
// clock told.
export function dragFollowed(paneId: string, blind = false): TraceEvent {
  return view(blind ? 'drag-blind' : 'drag-follow', paneId, '');
}

export function dragEnded(paneId: string, how: string, told: number, polled: number): TraceEvent {
  return view('drag-end', paneId, how, { how, told: String(told), polled: String(polled) });
}

// The keyboard's owner given OS focus: a view's pane, '' for the root. cause
// is what applied it, steal:<focusguard.GuardPhase> for a focus taken back;
// took false is a focus the OS did not make true.
export function keyboardApplied(paneId: string, cause: string, took: boolean): TraceEvent {
  return view('keyboard', paneId, cause, { took: String(took) });
}

export function viewFocused(paneId: string, tileId: string, focused: boolean): TraceEvent {
  return view(focused ? 'focus' : 'blur', paneId, tileId);
}

// A navigation is two records, because the gap between them is where a page
// hangs and the pane sits blank.
export function viewNav(paneId: string, tileId: string, done: boolean, url: string): TraceEvent {
  return view(done ? 'nav-done' : 'nav-start', paneId, url, { tile: tileId });
}

// message is viewutil.failLoadMessage, the same sentence the user's notice
// carries, so the trace and the notice row cannot disagree.
export function viewFailed(paneId: string, tileId: string, message: string): TraceEvent {
  return view('fail', paneId, message, { tile: tileId });
}

// Both native menus, because a menu that popped and a row that ran are two
// different stories when a click seems to have done nothing. A menu over a
// live view names its pane; the circle's declared choices have none.
export function menuOpened(menu: string, paneId?: string): TraceEvent {
  return { src: MENU, kind: 'open', msg: menu, ...(paneId ? { kv: { view: paneId } } : {}) };
}

export function menuChose(menu: string, row: string, paneId?: string): TraceEvent {
  return { src: MENU, kind: 'choose', msg: row, kv: { menu, ...(paneId ? { view: paneId } : {}) } };
}

export function windowFocused(focused: boolean): TraceEvent {
  return { src: WINDOW, kind: focused ? 'focus' : 'blur', msg: 'root window' };
}

// An agent's input main injected into a page: the step's kind, or keys, and
// how many events, never a key or a character.
export function agentInjected(paneId: string, kind: string, events: number): TraceEvent {
  return view('agent-input', paneId, kind, { events: String(events) });
}

// A look's picture of the window: the views drawn in it, the views that gave
// none, and its size, never its bytes.
export function pictured(views: number, unpainted: number, jpegBase64: string): TraceEvent {
  return { src: WINDOW, kind: 'picture', msg: 'root window', kv: { views: String(views), unpainted: String(unpainted), bytes: String(Buffer.byteLength(jpegBase64, 'base64')) } };
}

// The root renderer died: the canvas is gone, and with it the client's ring.
// reason and exitCode are Chromium's.
export function windowGone(reason: string, exitCode: number): TraceEvent {
  return { src: WINDOW, kind: 'gone', msg: 'root renderer', kv: { reason, exitCode: String(exitCode) } };
}

// The Go program in the root renderer ended; see ClientExitArgs.
export function clientExited(code: number, reason: string): TraceEvent {
  return { src: WINDOW, kind: 'client-exit', msg: reason, kv: { code: String(code) } };
}

// Chromium's hang verdict on the root renderer and its recovery, one kind
// each, so a frozen canvas reads as the span between them.
export function windowResponsive(responsive: boolean): TraceEvent {
  return { src: WINDOW, kind: responsive ? 'responsive' : 'unresponsive', msg: 'root renderer' };
}

// A navigation of the root window off the client, which main refused: a link
// or a file dropped on the canvas, or a script's own.
export function windowNavRefused(url: string): TraceEvent {
  return { src: WINDOW, kind: 'nav-refused', msg: shownAddress(url) };
}

// The canvas's own page failed to load, which leaves Chromium's error page.
export function windowLoadFailed(code: number, url: string, description: string): TraceEvent {
  return { src: WINDOW, kind: 'fail', msg: description, kv: { code: String(code), url } };
}

// What the window manager has made of the root window, read by window.ts on
// creation and on each Electron window event. It is the one window-geometry
// record: a window the user cannot resize or snap is diagnosed from these
// fields on a platform this repo's gates do not run.
interface WindowState {
  resizable: boolean;
  maximized: boolean;
  fullScreen: boolean;
  minimizable: boolean;
  maximizable: boolean;
  bounds: Bounds;
  workArea: { width: number; height: number };
  scaleFactor: number;
  platform: string;
  electron: string;
  // [0, 0] is Electron's unset, and is left out of the record.
  minSize: [number, number];
  maxSize: [number, number];
}

// A drag fires resize and move per frame, which would wash the ring, so those
// are recorded once they settle; every other cause is recorded as it fires.
export const WINDOW_SETTLE_MS = 250;

export function windowStateRecorder(record: (cause: string) => void): {
  now: (cause: string) => void;
  settle: (cause: string) => void;
  stop: () => void;
} {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return {
    now: record,
    settle: (cause) => {
      clearTimeout(timer);
      timer = setTimeout(() => record(cause), WINDOW_SETTLE_MS);
    },
    stop: () => clearTimeout(timer),
  };
}

// msg names the event that caused the read ('create', 'resize', 'maximize',
// ...), so a dump greps one kind and reads the cause beside it.
export function windowState(cause: string, s: WindowState): TraceEvent {
  const kv: Record<string, string> = {
    resizable: String(s.resizable),
    maximized: String(s.maximized),
    fullScreen: String(s.fullScreen),
    minimizable: String(s.minimizable),
    maximizable: String(s.maximizable),
    x: String(s.bounds.x),
    y: String(s.bounds.y),
    w: String(s.bounds.width),
    h: String(s.bounds.height),
    workW: String(s.workArea.width),
    workH: String(s.workArea.height),
    scale: String(s.scaleFactor),
    platform: s.platform,
    electron: s.electron,
  };
  if (s.minSize[0] || s.minSize[1]) kv.minSize = `${s.minSize[0]}x${s.minSize[1]}`;
  if (s.maxSize[0] || s.maxSize[1]) kv.maxSize = `${s.maxSize[0]}x${s.maxSize[1]}`;
  return { src: WINDOW, kind: 'state', msg: cause, kv };
}
