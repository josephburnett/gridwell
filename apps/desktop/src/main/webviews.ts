import { BaseWindow, WebContentsView, Menu, clipboard, session, WebContents } from 'electron';
import type { KeyboardInputEvent, MenuItemConstructorOptions, MouseInputEvent, MouseWheelInputEvent } from 'electron';
import { keyEvents, keyRefusal, pointerEvent, pointerRefusal, type AgentKeysArgs, type AgentPointerArgs, type AgentView } from './agentinput';
import * as path from 'node:path';
import type { WebContentsViewConstructorOptions } from 'electron';
import type { Bounds, ChangedEvent, FreezeResult, FrameEvent, NavEvent, ErrorEvent, NoticeSeverity, OpenBelowEvent, FreezeURLEvent, PointerReport, ViewPress, ZoomKeyEvent, EscapeKeyEvent, ViewGoneEvent } from './ipc';
import {
  SESSION_PARTITION,
  roundBounds,
  boundsEqual,
  parkedBounds,
  minWidthZoomFactor,
  composeZoom,
  serializeHistory,
  reviveNavigation,
  restoreRefused,
  restoreRefusedMessage,
  URL_MIN_LAYOUT_WIDTH,
  shouldSurfaceFailLoad,
  failLoadMessage,
  renderProcessGoneMessage,
  pageClosedMessage,
  zoomChordKey,
  webUrl,
  toContentPoint,
  viewPress,
  framePress,
  pointerReport,
} from './viewutil';
import { urlContextMenuTemplate } from './contextmenu';
import type { ViewFacts } from './mainstats';
import { capturable, captureAttempt, captureJpegBase64, describeAttempt, MIRROR_INTERVAL_MS, noFrames, tallyFrame, type MirrorTally } from './capture';
import { decideStreak, streakNotice, FRESH, StreakState } from './capturestreak';
import { decideApply, decideFocus, isPressInput, GuardPhase } from './focusguard';
import { trace, type TraceEvent } from './trace';
import {
  keyboardApplied,
  menuChose,
  menuOpened,
  VIEW,
  viewBounds,
  viewCreated,
  viewDestroyed,
  viewFailed,
  viewFocused,
  viewGone,
  viewMoved,
  viewNav,
  viewNavInPage,
  viewOpenRequested,
  viewRevived,
  viewShown,
  viewParkFrame,
  agentInjected,
} from './viewtrace';

// The live view's pane menu, as a trace record names it; register.ts names the
// other one.
const URL_MENU = 'url';

// __dirname is dist/main at runtime, so the compiled preload sits one level up.
const urlViewPreload = path.join(__dirname, '..', 'preload', 'urlview-preload.js');

// A webContents the focus guard watches: a view's entry, or the root's ('').
interface Guarded {
  paneId: string;
  // Main sees a press before the renderer does, so no page can delay or
  // suppress the count.
  presses: number;
  // Tracked so remove() can cancel it before the closure reads a closed view.
  focusSettle: ReturnType<typeof setTimeout> | null;
}

interface Entry extends Guarded {
  view: WebContentsView;
  // The pane the view serves now. move() re-keys the entry, so every handler
  // reads the pane here, never the one the view was placed on.
  tileId: string;
  // The address main placed the view on, or last saw it reach. A dead
  // renderer answers getURL() with nothing, so a notice reads this.
  url: string;
  // The renderer's name for this view (client/urlview.Gen), echoed on its
  // gone event.
  gen: number;
  bounds: Bounds;
  hidden: boolean;
  // Whether the main frame is between did-start-navigation and its load, which
  // capture() reads through capture.capturable.
  navigating: boolean;
  // userZoom is the tile's persisted content zoom; 0 means 1.0.
  userZoom: number;
  captureStreak: StreakState;
  mirrored: MirrorTally;
  // The pointer as the view last reported it, undefined while a press in a
  // frame with a widget of its own holds it, which input-event does not hear.
  pointer?: PointerReport;
  // The buttons an agent's press holds on the page, 0 for none, and its last
  // step, where a cancel lets go.
  agentHeld: number;
  agentAt?: AgentPointerArgs;
  // The change watch while another screen needs the tile's preview
  // (setNeeded): whether the frame subscription is armed, and whether the
  // page presented a change since fresh() last took it, and at which seq.
  watch: { armed: boolean; changed: boolean; changedSeq: number };
  // The mirror's last frame, when and at which seq it was taken, which
  // fresh() reuses.
  lastMirror?: { jpegBase64: string; at: number; seq: number };
}

// How a view ended outside remove(). close is whether its webContents is still
// open, as a crashed renderer's is; reason is what the trace says ended it.
interface Ending {
  reason: string;
  message: (url: string) => string;
  severity: NoticeSeverity;
  close: boolean;
}

interface RegistryCallbacks {
  onNav?: (ev: NavEvent) => void;
  // A mirror frame for the tile's preview cache; see mirror().
  onFrame?: (ev: FrameEvent) => void;
  // A needed view presented a change; see setNeeded.
  onChanged?: (ev: ChangedEvent) => void;
  // index.ts wires this to sendError; the registry knows nothing of IPC.
  onError?: (ev: ErrorEvent) => void;
  onOpenBelow?: (ev: OpenBelowEvent) => void;
  onFreezeURL?: (ev: FreezeURLEvent) => void;
  // The view takes every press over it, so this is the renderer's word of
  // each; see viewPress.
  onPress?: (ev: ViewPress) => void;
  onZoomKey?: (ev: ZoomKeyEvent) => void;
  onEscapeKey?: (ev: EscapeKeyEvent) => void;
  // A view ended outside remove(); see retire().
  onViewGone?: (ev: ViewGoneEvent) => void;
  // A view heard the pointer while a gesture is in flight; see setGesture.
  onPointer?: (ev: PointerReport) => void;
  // A view was added over the others; the agent box's strips go back on top.
  onViewAdded?: () => void;
  // True once the app quits: remove() and fresh() then capture nothing, as no
  // answer arrives.
  quitting?: () => boolean;
}

// How a view is made, injected so webviews.test.ts runs the registry under
// node with a fake.
type NewView = (opts: WebContentsViewConstructorOptions) => WebContentsView;

// Where the registry's records go, injected so webviews.test.ts reads them.
type Emit = (ev: TraceEvent) => void;

function noFreeze(): FreezeResult {
  return { jpegBase64: '', url: '', title: '', history: '' };
}

// WebviewRegistry owns the live url-tile WebContentsViews parented to the root
// window, one per paneId, all on SESSION_PARTITION, and which webContents holds
// OS focus. It knows nothing of IPC or the store: register.ts wires the
// Electron handlers to these methods.
export class WebviewRegistry {
  private readonly win: BaseWindow;
  private readonly root: WebContents;
  private readonly cb: RegistryCallbacks;
  private readonly entries = new Map<string, Entry>();
  // The panes the renderer last named in setNeeded.
  private needed = new Set<string>();
  // Orders a view's changes and mirror frames, which one millisecond can hold
  // both of.
  private seq = 0;
  // The keyboard's owner the renderer last named: a view's pane, '' for the
  // root. A pane holding no view here is the root's.
  private keyboard = '';
  // Whether the renderer last said a gesture is in flight.
  private inFlight = false;
  // Whether the registry is injecting an agent's event now: input-event
  // fires within sendInputEvent, so it reads the event its own.
  private injecting = false;
  private readonly rootGuard: Guarded = { paneId: '', presses: 0, focusSettle: null };
  // The e2e reads these through __gwRegistry to tell a synthetic
  // sendInputEvent lost in the input pipeline from a real relay bug.
  zoomChordRelays = 0;
  escapeRelays = 0;
  // The e2e reads this to see that an unread preview costs no capture.
  mirrorCalls = 0;

  private readonly newView: NewView;
  private readonly trace: Emit;

  constructor(win: BaseWindow, root: WebContents, cb: RegistryCallbacks = {}, newView: NewView = (o) => new WebContentsView(o), emit: Emit = trace) {
    this.win = win;
    this.root = root;
    this.cb = cb;
    this.newView = newView;
    this.trace = emit;
    root.on('input-event', (_event, input) => {
      if (isPressInput(input.type)) this.rootGuard.presses++;
    });
    root.on('focus', () => this.guard(this.rootGuard, () => root, 'focus-event', this.rootGuard.presses, false));
    // After the handler, by when the platform has restored its first
    // responder; see focusguard.decideApply.
    win.on('focus', () => setImmediate(() => this.applyKeyboard('window')));
  }

  // setKeyboard stores the owner the renderer derived and makes it true.
  setKeyboard(paneId: string): void {
    this.keyboard = paneId;
    this.applyKeyboard('told');
  }

  // setGesture stores whether a gesture is in flight: while one is, every
  // view's pointer is the renderer's, since its release can be heard there.
  setGesture(inFlight: boolean): void {
    this.inFlight = inFlight;
  }

  // pointerOf is the pointer as wc's view last reported it, undefined for any
  // other webContents or while the view cannot tell.
  pointerOf(wc: WebContents): PointerReport | undefined {
    for (const e of this.entries.values()) if (e.view.webContents === wc) return e.pointer;
    return undefined;
  }

  // Test-only: the owner main was last told.
  keyboardOwner(): string {
    return this.keyboard;
  }

  // applyKeyboard is the one call in main that focuses a webContents: the
  // owner's, or the root's when the owner's pane holds no view.
  private applyKeyboard(cause: string): void {
    const e = this.entries.get(this.keyboard);
    const wc = e ? e.view.webContents : this.root;
    let act;
    try {
      act = decideApply({ windowFocused: this.win.isFocused(), ownerHoldsOSFocus: wc.isFocused() });
    } catch {
      return; // a view or a window gone under this ends on its own event
    }
    if (act !== 'focus') return;
    wc.focus();
    this.trace(keyboardApplied(e ? e.paneId : '', cause, wc.isFocused()));
  }

  // Every notice the registry raises carries this one source, which
  // client/errsurface groups by; see viewtrace.VIEW. Everything here is a failure but the mirror's
  // recovery, so the severity defaults and only that caller passes one.
  private reportErr(message: string, severity: NoticeSeverity = 'error'): void {
    this.cb.onError?.({ source: `electron:${VIEW}`, message, severity });
  }

  // The canvas's own F11 handler cannot see the key while a view has focus.
  private toggleFullScreen(): void {
    this.win.setFullScreen(!this.win.isFullScreen());
  }

  // The bar circle's right-click pops the pane's menu; contextmenu.ts owns
  // which items appear, and this binds them to the view's webContents and the
  // clipboard.
  showMenu(paneId: string): void {
    const e = this.entries.get(paneId);
    if (!e) return;
    this.trace(menuOpened(URL_MENU, paneId));
    const wc = e.view.webContents;
    const nav = wc.navigationHistory;
    const template = urlContextMenuTemplate(
      { canGoBack: nav.canGoBack(), canGoForward: nav.canGoForward() },
      {
        copyURL: () => clipboard.writeText(wc.getURL()),
        back: () => this.goBack(paneId),
        forward: () => {
          if (nav.canGoForward()) nav.goForward();
        },
        reload: () => wc.reload(),
        freeze: () => this.cb.onFreezeURL?.({ paneId }),
        chose: (label) => this.trace(menuChose(URL_MENU, label, paneId)),
      },
    );
    Menu.buildFromTemplate(template as MenuItemConstructorOptions[]).popup({ window: this.win });
  }

  has(paneId: string): boolean {
    return this.entries.has(paneId);
  }

  paneIds(): string[] {
    return [...this.entries.keys()];
  }

  // paneOf is the pane whose live view wc is, undefined for any other.
  paneOf(wc: WebContents): string | undefined {
    for (const e of this.entries.values()) if (e.view.webContents === wc) return e.paneId;
    return undefined;
  }

  tileIdFor(paneId: string): string | undefined {
    return this.entries.get(paneId)?.tileId;
  }

  // Test-only: a harness drives real Chromium focus and input with it.
  webContentsFor(paneId: string): WebContents | undefined {
    return this.entries.get(paneId)?.view.webContents;
  }

  // Test-only: the bounds Electron last set, which say whether it is parked.
  viewBoundsFor(paneId: string): { x: number; y: number; width: number; height: number } | undefined {
    const e = this.entries.get(paneId);
    if (!e) return undefined;
    return (e.view as unknown as { getBounds(): { x: number; y: number; width: number; height: number } }).getBounds();
  }

  // The view is a child of the window's contentView, so it paints above the
  // root canvas renderer. Later bounds arrive through setBounds.
  async place(paneId: string, tileId: string, url: string, bounds: Bounds, contentZoom = 0, history = '', hidden = false, gen = 0): Promise<void> {
    const rounded = roundBounds(bounds);
    const partition = SESSION_PARTITION;
    await this.displace(paneId, tileId);
    const view = this.newView({
      webPreferences: {
        partition,
        contextIsolation: true,
        nodeIntegration: false,
        // Stacked levels keep running while parked, so a call keeps ringing.
        backgroundThrottling: false,
        preload: urlViewPreload,
        // The preload tells a right-click from a right-drag in the frame the
        // press landed in, an iframe's included; it exposes nothing to a page.
        nodeIntegrationInSubFrames: true,
      },
    });
    // hidden starts from the renderer's verdict for this draw, which keeps a
    // view placed under an open menu off the canvas overlay.
    const e: Entry = { view, paneId, tileId, url, gen, bounds: rounded, hidden, navigating: false, userZoom: contentZoom, presses: 0, focusSettle: null, captureStreak: FRESH, mirrored: noFrames(), agentHeld: 0, watch: { armed: false, changed: false, changedSeq: 0 } };
    // Nothing Chromium would open as a window or tab spawns a BrowserWindow.
    view.webContents.setWindowOpenHandler(({ url: target }) => {
      const below = webUrl(target);
      this.trace(viewOpenRequested(e.paneId, target, !!below));
      if (below) {
        this.cb.onOpenBelow?.({ paneId: e.paneId, url: below });
      }
      return { action: 'deny' };
    });
    // window.ts handles F11 on the canvas, but a focused live view owns OS
    // keyboard focus, so that handler never sees the key. The zoom chord is
    // relayed, not applied, because setZoom from main would skip the
    // renderer's cache and its write. A parked view is off screen, so the Esc
    // it hears is the canvas's: a press the view forwarded keeps OS focus here
    // through the drag it became, and that drag owns Esc.
    view.webContents.on('before-input-event', (event, input) => {
      if (input.type !== 'keyDown') return;
      if (input.key === 'F11') {
        this.toggleFullScreen();
        event.preventDefault();
        return;
      }
      if (input.key === 'Escape' && e.hidden) {
        this.escapeRelays++;
        this.cb.onEscapeKey?.({ paneId: e.paneId });
        event.preventDefault();
        return;
      }
      const key = zoomChordKey(input);
      if (key) {
        this.zoomChordRelays++;
        this.cb.onZoomKey?.({ paneId: e.paneId, key });
        event.preventDefault();
      }
    });
    this.entries.set(paneId, e);
    this.trace(viewCreated(paneId, tileId, url));
    this.win.contentView.addChildView(view);
    this.cb.onViewAdded?.();
    view.setBounds(hidden ? parkedBounds(rounded.width, rounded.height) : rounded);
    this.wireNav(e);
    this.applyMinWidthZoom(e);
    if (this.needed.has(paneId)) this.watch(e);
    // addChildView and loadURL hand the new widget OS focus, whoever owns it;
    // a grab after this is the guard's.
    this.applyKeyboard('place');
    // reviveNavigation owns the tie-break between the persisted back-stack and
    // the tile's user-editable address.
    const nav = reviveNavigation(url, history);
    this.trace(viewRevived(paneId, tileId, nav.kind, url));
    if (nav.kind === 'restore') {
      // A url Chromium refuses outright commits nothing and fires no
      // did-fail-load, so the pane sits blank and this report is the only
      // notice. Loading the address after it would only repeat the refusal:
      // reviveNavigation restores a stack only when its active entry is that
      // same address.
      view.webContents.navigationHistory
        .restore({ entries: nav.history.entries, index: nav.history.index })
        .catch((err: unknown) => {
          if (restoreRefused(this.entries.get(e.paneId) === e, err)) {
            this.reportErr(restoreRefusedMessage(e.paneId, err));
          }
        });
    } else {
      void view.webContents.loadURL(url);
    }
  }

  // displace removes a view still on paneId. The renderer closes a pane's own
  // view (closeURLStream, the one freeze writeback) before another takes it,
  // so this loses that view's final frame; a failed remove() has said so.
  private async displace(paneId: string, tileId: string): Promise<void> {
    const stale = this.entries.get(paneId);
    if (!stale) return;
    this.reportErr(`pane ${paneId}: live view replaced (${stale.tileId} → ${tileId}) without a close; its final frame is lost`);
    await this.remove(paneId).catch(() => {});
  }

  setBounds(paneId: string, bounds: Bounds): void {
    const e = this.entries.get(paneId);
    if (!e) return;
    const rounded = roundBounds(bounds);
    if (boundsEqual(e.bounds, rounded)) return;
    e.bounds = rounded;
    this.trace(viewBounds(paneId, e.tileId, rounded));
    if (!e.hidden) {
      e.view.setBounds(rounded);
    }
    this.applyMinWidthZoom(e);
  }

  // heardInFrame lands a press the preload of a frame of sender's page heard,
  // counted as input-event counts one, when input-event missed it; see
  // viewutil.framePress.
  heardInFrame(sender: WebContents, processes: number[], a: unknown): void {
    for (const e of this.entries.values()) {
      if (e.view.webContents !== sender) continue;
      const press = framePress(this.win, e.paneId, processes, a);
      if (!press) return;
      e.presses++;
      e.pointer = undefined;
      this.cb.onPress?.(press);
      return;
    }
  }

  // One step of a single-finger drag becomes a mouseWheel, because Chromium
  // does not gesture-scroll raw touches inside an embedded WebContentsView (see
  // urlview-preload.ts). The content follows the finger; the harness pins it.
  touchScroll(sender: WebContents, p: { sx: number; sy: number; dx: number; dy: number }): void {
    for (const e of this.entries.values()) {
      if (e.view.webContents !== sender) continue;
      const c = toContentPoint(this.win, p);
      e.view.webContents.sendInputEvent({
        type: 'mouseWheel',
        x: c.x - e.bounds.x,
        y: c.y - e.bounds.y,
        deltaX: p.dx,
        deltaY: p.dy,
        // Precise deltas, so the page tracks the finger 1:1 instead of running
        // the wheel's animated smoothing.
        hasPreciseScrollingDeltas: true,
      });
      return;
    }
  }

  // Keeps a narrow pane from reflowing to a cramped mobile layout;
  // minWidthZoomFactor owns the arithmetic.
  private applyMinWidthZoom(e: Entry): void {
    const z = composeZoom(minWidthZoomFactor(e.bounds.width, URL_MIN_LAYOUT_WIDTH), e.userZoom);
    try {
      e.view.webContents.setZoomFactor(z);
    } catch {
      // webContents not ready yet; wireNav re-applies on did-finish-load.
    }
  }

  setZoom(paneId: string, zoom: number): void {
    const e = this.entries.get(paneId);
    if (!e) return;
    e.userZoom = zoom;
    this.applyMinWidthZoom(e);
  }

  // Parking rather than destroying is what lets a canvas overlay paint where
  // the native view sits. syncURLViews calls this every draw.
  // A park is the one moment the pane reads its own preview, so it asks for
  // the frame the view shows and moves it off at once: the gesture that parked
  // it draws under it, and the copy of a parked view still answers.
  setHidden(paneId: string, hidden: boolean): void {
    const e = this.entries.get(paneId);
    if (!e || e.hidden === hidden) return;
    // Before the flip, because capture reads hidden before its first await.
    const asked = Date.now();
    if (hidden) void this.mirror(paneId).then(() => this.trace(viewParkFrame(paneId, e.tileId, Date.now() - asked)));
    e.hidden = hidden;
    this.trace(viewShown(paneId, e.tileId, hidden));
    this.applyKeyboard(hidden ? 'park' : 'unpark');
    e.view.setBounds(hidden ? parkedBounds(e.bounds.width, e.bounds.height) : e.bounds);
  }

  // move hands the view on fromPaneId to toPaneId with its page: the entry is
  // re-keyed and takes the new pane's bounds and verdicts, and nothing
  // navigates. It throws when fromPaneId holds no view, which the renderer
  // hears as a refusal and drops the handle it moved. Absent bounds keep the
  // view's own, for a pane not laid out yet.
  move(fromPaneId: string, toPaneId: string, bounds: Bounds | undefined, hidden: boolean): void {
    const e = this.entries.get(fromPaneId);
    if (!e) throw new Error(`pane ${fromPaneId}: no live view to move`);
    if (toPaneId !== fromPaneId) void this.displace(toPaneId, e.tileId);
    // The settle was armed for the old pane.
    this.take(e);
    e.paneId = toPaneId;
    this.entries.set(toPaneId, e);
    if (bounds) e.bounds = roundBounds(bounds);
    e.hidden = hidden;
    e.view.setBounds(hidden ? parkedBounds(e.bounds.width, e.bounds.height) : e.bounds);
    this.applyMinWidthZoom(e);
    this.trace(viewMoved(fromPaneId, toPaneId, e.tileId));
    this.applyKeyboard('move');
  }

  async remove(paneId: string): Promise<FreezeResult> {
    const e = this.entries.get(paneId);
    if (!e) return noFreeze();
    this.take(e);
    this.unwatch(e);

    // Chromium flushes localStorage lazily, so an abrupt close() can drop a
    // site's unsubmitted comment draft.
    try {
      session.fromPartition(SESSION_PARTITION).flushStorageData();
    } catch {
      // The durable cookies and storage flush on quit regardless.
    }

    // bridgeRemove in client/wasm/url_stream_client.go drops an empty freeze
    // rather than writing back, so a good preview survives.
    const freeze = this.cb.quitting?.() ? noFreeze() : await this.stateOf(e, 'view crashed while closing — preview not updated');
    // Even when the capture failed: a view left attached sits blank over what
    // it ascended into, and its page outlives a window destroyed under it.
    try {
      if (!this.win.isDestroyed()) this.win.contentView.removeChildView(e.view);
    } catch (err) {
      this.reportErr('failed to detach live view — ascend may leave a blank overlay: ' + String(err));
    }
    e.view.webContents?.close();
    this.trace(viewDestroyed(paneId, e.tileId, freeze.url, freeze.jpegBase64, e.mirrored));
    this.applyKeyboard('remove');
    return freeze;
  }

  // What remove() answers, of a view that stays live: a copy of its tile is
  // of the page as it is now. Empty when the pane holds no view or it crashed.
  async snapshot(paneId: string): Promise<FreezeResult> {
    const e = this.entries.get(paneId);
    return e ? this.stateOf(e, `pane ${paneId}: view crashed while it was copied — the copy keeps the tile's old preview`) : noFreeze();
  }

  // fresh is what snapshot() answers, for a capture another screen needs
  // (pane.Fresh): the mirror's last frame when it was taken since the change
  // and within two of its rounds, else a capture; the page is watched for the
  // next change from before it is taken.
  async fresh(paneId: string): Promise<FreezeResult> {
    const e = this.entries.get(paneId);
    // A quit takes no capture, as remove() takes none.
    if (!e || this.cb.quitting?.()) return noFreeze();
    const since = e.watch.changedSeq;
    e.watch.changed = false;
    if (this.needed.has(paneId)) this.watch(e);
    const m = e.lastMirror;
    const reuse = m && m.seq > since && Date.now() - m.at < 2 * MIRROR_INTERVAL_MS ? m.jpegBase64 : undefined;
    return this.stateOf(e, `pane ${paneId}: view crashed while its preview was taken — the tile keeps its old preview`, reuse);
  }

  // setNeeded names the panes whose tile another screen needs the preview of;
  // each such view is watched for a change, which onChanged tells once until
  // fresh() takes it, and every other is not.
  setNeeded(paneIds: readonly string[]): void {
    this.needed = new Set(paneIds);
    for (const e of this.entries.values()) {
      if (this.needed.has(e.paneId)) this.watch(e);
      else this.unwatch(e);
    }
  }

  // watch arms e's frame subscription, which Chromium calls on every frame
  // the page presents and on none while it is idle: the one change signal a
  // page gives, since capturePage presents nothing. Its start presents one
  // frame of what is already there, which is no change. The first change
  // ends it, so a page that animates costs one frame, not one per paint.
  private watch(e: Entry): void {
    if (e.watch.armed || e.watch.changed) return;
    let started = false;
    try {
      e.view.webContents.beginFrameSubscription(false, () => {
        if (!started) {
          started = true;
          return;
        }
        if (!e.watch.armed) return;
        this.unwatch(e);
        e.watch.changed = true;
        e.watch.changedSeq = ++this.seq;
        this.cb.onChanged?.({ paneId: e.paneId, tileId: e.tileId });
      });
      e.watch.armed = true;
    } catch {
      // A view whose webContents is gone has said so through retire.
    }
  }

  private unwatch(e: Entry): void {
    if (!e.watch.armed) return;
    e.watch.armed = false;
    try {
      e.view.webContents?.endFrameSubscription();
    } catch {
      // As watch.
    }
  }

  // The view's page, or empty with crashed surfaced, so the user knows why the
  // tile went stale, when the view is gone. frame is a JPEG already in hand.
  private async stateOf(e: Entry, crashed: string, frame?: string): Promise<FreezeResult> {
    try {
      const wc = e.view.webContents;
      const nav = wc.navigationHistory;
      return {
        url: wc.getURL(),
        title: wc.getTitle(),
        history: serializeHistory(nav.getAllEntries(), nav.getActiveIndex()),
        jpegBase64: frame ?? (await captureJpegBase64(e.view)),
      };
    } catch {
      this.reportErr(crashed);
      return noFreeze();
    }
  }

  // agentPointer plays one of an agent's pointer steps into the page on its
  // pane (agentinput.ts): '' when it went, or why not. A cancel lets go of
  // the agent's press where its last step was, unless a hand's press took
  // the button since.
  agentPointer(a: AgentPointerArgs): string {
    const e = this.entries.get(a.paneId);
    if (a.kind === 'cancel') {
      if (!e || e.agentHeld === 0 || !e.agentAt) return '';
      a = { ...e.agentAt, kind: 'cancel', buttons: 0 };
    }
    const why = pointerRefusal(a, e && this.agentView(e));
    if (why || !e) return why;
    this.inject(e, [pointerEvent(a, e.bounds, this.win.getContentBounds())]);
    if (a.kind !== 'wheel') {
      e.agentHeld = a.buttons;
      e.agentAt = a.kind === 'down' ? a : { ...a, button: e.agentAt?.button ?? a.button };
    }
    this.trace(agentInjected(e.paneId, a.kind, 1));
    return '';
  }

  // agentKeys presses an agent's keys in turn on the page on their pane, the
  // keyboard's owner: '' when they went, or why not.
  agentKeys(a: AgentKeysArgs): string {
    const e = this.entries.get(a.paneId);
    const why = keyRefusal(a.paneId, e && this.agentView(e));
    if (why || !e) return why;
    const evs = a.keys.flatMap(keyEvents);
    this.inject(e, evs);
    this.trace(agentInjected(e.paneId, 'keys', evs.length));
    return '';
  }

  // agentHolds is whether an agent's press holds a button on wc's page.
  agentHolds(wc: WebContents): boolean {
    for (const e of this.entries.values()) if (e.view.webContents === wc) return e.agentHeld !== 0;
    return false;
  }

  // injectingNow is whether the input event being heard is the registry's.
  injectingNow(): boolean {
    return this.injecting;
  }

  private agentView(e: Entry): AgentView {
    return { bounds: e.bounds, hidden: e.hidden, held: e.agentHeld, keyboard: this.keyboard === e.paneId };
  }

  // inject is the one call in main that sends an agent's input, and only
  // into a view's webContents: the root holds no entry.
  private inject(e: Entry, evs: (MouseInputEvent | MouseWheelInputEvent | KeyboardInputEvent)[]): void {
    this.injecting = true;
    try {
      for (const ev of evs) e.view.webContents.sendInputEvent(ev);
    } finally {
      this.injecting = false;
    }
  }

  // Every live view's renderer and whether it is parked, for main's stats.
  views(): ViewFacts[] {
    return [...this.entries.values()].map((e) => ({ paneId: e.paneId, pid: e.view.webContents.getOSProcessId(), hidden: e.hidden }));
  }

  // A frame for mirroring, or '' when there is no live view or the attempt
  // failed. capturable owns which panes are an attempt at all.
  async capture(paneId: string): Promise<string> {
    const e = this.entries.get(paneId);
    return e ? (await this.frameOf(e)).jpegBase64 : '';
  }

  // After the await it reads e, never the map, which a move or place re-keys.
  private async frameOf(e: Entry): Promise<{ jpegBase64: string; ms: number }> {
    const none = { jpegBase64: '', ms: 0 };
    if (!capturable(e)) return none;
    const attempt = await captureAttempt(e.view);
    // A view that ended while the frame was taken has already said so.
    if (this.entries.get(e.paneId) !== e) return none;
    const decision = decideStreak(e.captureStreak, attempt.kind);
    e.captureStreak = decision.state;
    const report = decision.report;
    if (report) {
      // A recovery is reported too, or the failing report reads as permanent.
      const notice = streakNotice(e.paneId, report, describeAttempt(attempt));
      this.reportErr(notice.message, notice.severity);
    }
    return attempt.kind === 'ok' ? attempt : none;
  }

  // mirror captures one frame into the tile's preview cache, where every pane
  // showing the tile reads it. It settles with no frame rather than rejecting.
  async mirror(paneId: string): Promise<void> {
    this.mirrorCalls++;
    const e = this.entries.get(paneId);
    if (!e) return;
    const { jpegBase64, ms } = await this.frameOf(e);
    if (!jpegBase64) return;
    e.lastMirror = { jpegBase64, at: Date.now(), seq: ++this.seq };
    tallyFrame(e.mirrored, ms, jpegBase64);
    this.cb.onFrame?.({ paneId: e.paneId, tileId: e.tileId, jpegBase64, ms });
  }

  // The one back action: the bar's button and the menu's Back.
  goBack(paneId: string): void {
    const e = this.entries.get(paneId);
    if (!e) return;
    const nav = e.view.webContents.navigationHistory;
    if (nav.canGoBack()) nav.goBack();
  }

  // reload loads url in the pane's view, the navigation place makes, for a
  // page its source changed (urlview.PageMoved).
  reload(paneId: string, url: string): void {
    const e = this.entries.get(paneId);
    if (!e) return;
    void e.view.webContents.loadURL(url);
  }

  async removeAll(): Promise<void> {
    await Promise.all(this.paneIds().map((id) => this.remove(id)));
  }

  private wireNav(e: Entry): void {
    const emit = () => {
      const url = e.view.webContents.getURL();
      if (url) e.url = url;
      this.cb.onNav?.({ paneId: e.paneId, tileId: e.tileId, url, title: e.view.webContents.getTitle() });
    };
    e.view.webContents.on('did-navigate', emit);
    e.view.webContents.on('did-navigate-in-page', (_event, url: string, isMainFrame: boolean) => {
      if (isMainFrame && url !== e.url) this.trace(viewNavInPage(e.paneId, e.tileId, url));
      emit();
    });
    e.view.webContents.on('page-title-updated', emit);
    // isPressInput excludes the registry's own mouseWheel injection.
    e.view.webContents.on('input-event', (_event, input) => {
      if (isPressInput(input.type)) e.presses++;
      const agent = this.injecting;
      // A hand's press takes the button from an agent's held there.
      if (!agent && input.type === 'mouseDown') e.agentHeld = 0;
      const ie = input as Partial<MouseInputEvent> & { type: string };
      const press = viewPress(this.win, e.paneId, ie);
      if (press) this.cb.onPress?.(agent ? { ...press, agent } : press);
      const at = pointerReport(this.win, ie);
      if (!at) return;
      e.pointer = at;
      if (this.inFlight && !press) this.cb.onPointer?.(agent ? { ...at, agent } : at);
    });
    // A page-initiated navigation makes Chromium focus the new document's
    // widget, and the grab can re-land asynchronously after any one navigation
    // event, so the guard sits on the focus event.
    e.view.webContents.on('focus', () => {
      this.trace(viewFocused(e.paneId, e.tileId, true));
      this.guard(e, () => e.view.webContents, 'focus-event', e.presses, false);
    });
    e.view.webContents.on('blur', () => this.trace(viewFocused(e.paneId, e.tileId, false)));
    // Both halves of a navigation, because the gap between them is where a
    // page hangs with the pane sitting blank.
    // A same-document navigation keeps the surface and fires no load, so
    // counting one would strand the flag and stop the mirror for good.
    e.view.webContents.on('did-start-navigation', (details) => {
      if (!details.isMainFrame || details.isSameDocument) return;
      e.navigating = true;
      this.trace(viewNav(e.paneId, e.tileId, false, details.url));
    });
    // zoomFactor resets across cross-origin navigations.
    e.view.webContents.on('did-finish-load', () => {
      e.navigating = false;
      // The view can die between the load and this callback, and a read of a
      // destroyed WebContents throws uncaught in main, which hangs it behind
      // an error dialog.
      try {
        this.trace(viewNav(e.paneId, e.tileId, true, e.view.webContents.getURL()));
      } catch {
        return;
      }
      this.applyMinWidthZoom(e);
    });

    e.view.webContents.on(
      'did-fail-load',
      (_event, errorCode, errorDescription, validatedURL, isMainFrame) => {
        if (!isMainFrame) return;
        // Every way a navigation ends clears the flag, an abort included, or
        // the pane's mirror would never be read again.
        e.navigating = false;
        const message = failLoadMessage(validatedURL, errorDescription, errorCode);
        // Traced even when it is not surfaced: an aborted navigation is noise
        // on the notice row and evidence in a dump.
        this.trace(viewFailed(e.paneId, e.tileId, message));
        if (!shouldSurfaceFailLoad(errorCode, isMainFrame)) return;
        this.reportErr(message);
      },
    );

    // A dead renderer leaves a blank view, so the view is gone and the next
    // descent places a new one.
    e.view.webContents.on('render-process-gone', (_event, details) =>
      this.retire(e, { reason: details.reason, message: (url) => renderProcessGoneMessage(url, details.reason), severity: 'error', close: true }),
    );
    // A page that calls window.close() destroys its webContents with no word
    // to the renderer.
    e.view.webContents.on('destroyed', () => this.retire(e, { reason: 'closed', message: pageClosedMessage, severity: 'info', close: false }));
  }

  // guard asks focusguard.decideFocus about a webContents that took OS focus.
  // A view can die outside remove(), and a read of a destroyed WebContents
  // throws uncaught inside a timer, hanging main behind an error dialog, so the
  // settle reads isFocused() inside a catch.
  private guard(g: Guarded, wc: () => WebContents, phase: GuardPhase, pressesAtFocus: number, alreadyApplied: boolean): void {
    let holdsOSFocus = true; // at 'focus-event' the event is the evidence
    let windowFocused: boolean;
    try {
      if (phase === 'settle') holdsOSFocus = wc().isFocused();
      windowFocused = this.win.isFocused();
    } catch {
      return; // the view or the window died between the grab and this settle
    }
    const owner = this.entries.get(this.keyboard)?.paneId ?? '';
    const act = decideFocus({
      phase,
      isOwner: g.paneId === owner,
      windowFocused,
      holdsOSFocus,
      pressesAtFocus,
      pressesNow: g.presses,
      alreadyApplied,
    });
    if (act.kind === 'allow') return;
    if (act.kind === 'apply') this.applyKeyboard(`steal:${phase}`);
    if (act.settleMs === null) return;
    if (g.focusSettle) clearTimeout(g.focusSettle);
    const applied = act.kind === 'apply';
    g.focusSettle = setTimeout(() => {
      g.focusSettle = null;
      if (g !== this.rootGuard && this.entries.get(g.paneId) !== g) return; // removed or moved meanwhile
      this.guard(g, wc, 'settle', pressesAtFocus, applied);
    }, act.settleMs);
  }

  // take drops the pane's entry and its focus settle, whose closure holds the
  // view and would throw uncaught in main firing after close().
  private take(e: Entry): void {
    this.entries.delete(e.paneId);
    if (e.focusSettle) clearTimeout(e.focusSettle);
    e.focusSettle = null;
  }

  // retire is the one owner of "the view is gone" for a webContents that ended
  // outside remove(): the entry goes at once, so every later call for the pane
  // is a no-op and remove() answers an empty freeze, and the renderer is told
  // so the pane shows the tile's frozen preview instead of a blank view.
  private retire(e: Entry, end: Ending): void {
    const paneId = e.paneId;
    // remove() takes the entry before it closes the view.
    if (this.entries.get(paneId) !== e) return;
    this.take(e);
    const url = e.url;
    try {
      this.win.contentView.removeChildView(e.view);
    } catch {
      // A view whose webContents is gone may already be detached.
    }
    if (end.close) {
      try {
        e.view.webContents.close();
      } catch (err) {
        this.reportErr(`pane ${paneId}: failed to close a dead view: ${String(err)}`);
      }
    }
    this.trace(viewGone(paneId, e.tileId, url, end.reason, e.mirrored));
    this.applyKeyboard('gone');
    this.cb.onViewGone?.({ paneId, tileId: e.tileId, gen: e.gen });
    this.reportErr(end.message(url), end.severity);
  }
}

