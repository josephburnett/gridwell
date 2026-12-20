// The renderer-to-main IPC contract for native url tiles. Main and the preload
// bridge both import it, so the two sides cannot drift. `bounds` is
// panebox.ContentBox's rect in CSS px, which setBounds takes as DIP 1:1.

export interface Bounds {
  x: number;
  y: number;
  width: number;
  height: number;
}

// Renderer → main (invoke/handle, awaitable).
export const CH = {
  place: 'gw:place',       // PlaceArgs → void
  setBounds: 'gw:setBounds', // SetBoundsArgs → void
  setHidden: 'gw:setHidden', // SetHiddenArgs → void
  setZoom: 'gw:setZoom', // SetZoomArgs → void (user content zoom)
  remove: 'gw:remove',     // PaneRef → FreezeResult
  snapshot: 'gw:snapshot', // PaneRef → FreezeResult, the view kept live
  fresh: 'gw:fresh', // PaneRef → FreezeResult, a capture another screen needs, the view kept live
  goBack: 'gw:goBack',     // PaneRef → void
  reload: 'gw:reload',     // ReloadArgs → void
  showMenu: 'gw:showMenu', // PaneRef → void. The bar circle's right-click
                           // over a live url: the pane's menu.
  choiceMenu: 'gw:choiceMenu', // ChoiceMenuArgs → string | null (the chosen id,
                               // null if dismissed). The renderer declares the
                               // rows; main knows nothing of what they mean.
  setMirrored: 'gw:setMirrored', // MirroredArgs → void
  setNeeded: 'gw:setNeeded', // NeededArgs → void
  move: 'gw:move', // MoveArgs → void; rejects when fromPaneId holds no view
  setKeyboard: 'gw:setKeyboard', // KeyboardArgs → void: the keyboard's owner
  rightForwardEnded: 'gw:rightForwardEnded', // ForwardArgs → void: the gesture that forward armed is over
  setGesture: 'gw:setGesture', // GestureArgs → void: whether a gesture is in flight
  handOverTrace: 'gw:handOverTrace', // void → string: '' once the node holds
                                     // main's trace records, else why not.
  clientExit: 'gw:clientExit', // ClientExitArgs → void: from web/index.html's loader
  setAgentBox: 'gw:setAgentBox', // AgentBoxArgs → void: the orange box's edges over live views
  agentPointer: 'gw:agentPointer', // AgentPointerArgs → string: an agent's pointer step into a page, '' or why not
  agentKeys: 'gw:agentKeys', // AgentKeysArgs → string: an agent's keys into a page, '' or why not
} as const;

// Live url view's preload → main (send, fire-and-forget), from every frame of
// the page. Main hears a press itself (EV.press) in every frame of the main
// frame's widget; the preload says what only the page's own events tell.
export const VIEW = {
  press: 'gw:view-press',           // { button, sx?, sy? }: a press in a frame with a widget of its own, which main's input-event does not hear; no point for a touch
  rightdown: 'gw:view-rightdown',   // ScreenPoint: the right press main sent as EV.press became a drag at this move
  touchscroll: 'gw:view-touchscroll', // ViewTouchScroll — single-finger drag over live content
} as const;

// Main → renderer (send, fire-and-forget).
export const EV = {
  frame: 'gw:frame', // FrameEvent
  changed: 'gw:changed', // ChangedEvent — a needed view presented a change
  nav: 'gw:nav',     // NavEvent
  press: 'gw:press', // ViewPress — a press over a live url view, from any of its frames
  rightForward: 'gw:right-forward',   // ForwardStart — the last right press became a drag
  rightMoveForward: 'gw:right-move-forward', // ForwardedRightdown — a move of that drag, which the view keeps
  rightUpForward: 'gw:right-up-forward',     // ForwardedRightdown — its release
  error: 'gw:error', // ErrorEvent — see ErrorEvent below
  openBelow: 'gw:open-below', // OpenBelowEvent — a live view's new-window or ctrl-click link
  freezeUrl: 'gw:freeze-url', // FreezeURLEvent — the context menu's explicit freeze gesture
  zoomKey: 'gw:zoom-key', // ZoomKeyEvent — the content-zoom chord pressed while a live view owns focus
  escapeKey: 'gw:escape-key', // EscapeKeyEvent — Esc pressed while a parked live view owns focus
  viewGone: 'gw:view-gone', // ViewGoneEvent — a live view ended outside a remove
  pointer: 'gw:pointer', // PointerReport — a live view heard the pointer while a gesture is in flight
} as const;

// Screen coordinates, independent of the page's zoomFactor.
export interface ScreenPoint {
  sx: number;
  sy: number;
}

// A press main heard on a live view's webContents: the pane the view serves,
// the DOM button, and the point in canvas pixels, absent for a touch, whose
// input event carries none. buttons is MouseEvent.buttons, present only for a
// press main's input-event heard.
export interface ViewPress {
  paneId: string;
  button: number;
  x?: number;
  y?: number;
  buttons?: number;
  // A press main injected for an agent (CH.agentPointer), which takes
  // nothing back.
  agent?: boolean;
}

// The pointer as a live view heard it, in canvas pixels, with the buttons held
// as MouseEvent.buttons spells them, absent when the event says nothing of
// them, which is not none held.
export interface PointerReport {
  x: number;
  y: number;
  buttons?: number;
  // A move main injected for an agent.
  agent?: boolean;
}

// One step of a single-finger drag, which main injects as a mouseWheel. dx/dy
// are the movement since the last step.
export interface ViewTouchScroll {
  sx: number;
  sy: number;
  dx: number;
  dy: number;
}

// One right-drag main forwards from a live view: EV.rightForward names it,
// and the page echoes it on CH.rightForwardEnded exactly once, when the
// gesture it armed ends or at once when it armed none.
export interface ForwardArgs {
  id: number;
}

// EV.rightForward: the forward's id and, when main heard the press, the
// pointer as the view last reported it, which may already be the release.
export interface ForwardStart extends ForwardArgs, Partial<PointerReport> {}

// Whether a gesture is in flight, Armed.InFlight's answer in client/gesture.
// While it is, main reports every live view's pointer (EV.pointer).
export interface GestureArgs {
  inFlight: boolean;
}

// Window-content coordinates, which equal the renderer's canvas pixels 1:1.
export interface ForwardedRightdown {
  x: number;
  y: number;
}

export interface PaneRef {
  paneId: string;
}

// The pane's view loads url: its page's source changed it.
export interface ReloadArgs {
  paneId: string;
  url: string;
}

// One choice in a menu the renderer declared. client/circlemenu owns the rows;
// nothing here reads id or label for a decision. `checked` is the row's state,
// and a row that names no state — an action, like the trace dump — declares
// none, so the menu can draw it as an action instead of an unchecked radio.
export interface ChoiceItem {
  id: string;
  label: string;
  checked?: boolean;
}

export interface ChoiceMenuArgs {
  items: ChoiceItem[];
}

export interface PlaceArgs {
  paneId: string;
  tileId: string;
  // The renderer's per-draw gesture-hide verdict at placement, so a view
  // placed under an open menu starts parked. The registry must not infer it
  // from whichever setHidden arrived last.
  hidden?: boolean;
  url: string;
  bounds: Bounds;
  // The tile's persisted user content zoom; absent means 1.0.
  contentZoom?: number;
  // The persisted back-stack; when valid the view restores it.
  history?: string;
  // client/urlview.Gen, which ViewGoneEvent echoes.
  gen?: number;
}

// A live view handed to another pane with its page: the takeover that neither
// closes nor places one (pane.TakeOver).
export interface MoveArgs {
  fromPaneId: string;
  toPaneId: string;
  // Absent keeps the view's own bounds, for a pane not laid out yet.
  bounds?: Bounds;
  // The verdict PlaceArgs carries, for the pane the view now serves.
  hidden: boolean;
}

// The keyboard's owner, client/gesture.Keyboard's answer: the pane whose live
// view's page takes the typing, '' for the root webContents. The renderer
// sends it whenever it applies the owner, and main makes it true.
export interface KeyboardArgs {
  paneId: string;
}

// The Go program ended, which the client never does but by dying. code is
// its exit code, -1 when it threw instead; reason is what the screen says.
export interface ClientExitArgs {
  code: number;
  reason: string;
}

// The live panes whose preview another pane shows, pane.Mirrored's answer, which
// replaces the last set. Empty stops the mirror pump.
export interface MirroredArgs {
  paneIds: string[];
}

export interface SetZoomArgs {
  paneId: string;
  zoom: number;
}

export interface SetBoundsArgs {
  paneId: string;
  bounds: Bounds;
}

export interface SetHiddenArgs {
  paneId: string;
  hidden: boolean;
}

// What the renderer persists as the tile's frozen preview.
export interface FreezeResult {
  // Empty if the capture failed.
  jpegBase64: string;
  url: string;
  title: string;
  // viewutil.serializeHistory's output, or '' when not captured.
  history: string;
}

export interface FrameEvent {
  paneId: string;
  tileId: string;
  jpegBase64: string;
  // The frame's ms in main (capture.MirrorTally), for the page's totals.
  ms: number;
}

// A view setNeeded names presented a frame since fresh() last took it.
export interface ChangedEvent {
  paneId: string;
  tileId: string;
}

export interface NavEvent {
  paneId: string;
  tileId: string;
  url: string;
  title: string;
}

// The renderer splits the pane and opens the link as an ephemeral visit.
export interface OpenBelowEvent {
  paneId: string;
  url: string;
}

// The renderer tears the view down with the usual freeze writeback and
// persists the standing frozen intent.
export interface FreezeURLEvent {
  paneId: string;
}

// The content-zoom chord pressed while a live url view owns OS keyboard focus,
// relayed so applyContentZoom runs as if it had been typed on the canvas.
export interface ZoomKeyEvent {
  paneId: string;
  key: string;
}

// Esc pressed while a parked live view owns OS keyboard focus, relayed so a
// drag in flight can let go (gesture.Escape).
export interface EscapeKeyEvent {
  paneId: string;
}

// The live view on this pane ended on its own, a page that closed itself or a
// renderer that died, so the renderer drops its handle and the pane shows the
// tile's frozen preview. Nothing was captured: the view was gone before anything
// could be.
export interface ViewGoneEvent {
  paneId: string;
  tileId: string;
  // The gen the view was placed with: the renderer drops only that handle,
  // never a later view of the same tile in the same pane.
  gen: number;
}

// How loudly a notice presents, decided where the report is made and read by
// client/wasm/webview_bridge.go onto client/errsurface.Severity, which owns
// what each one means. This is the wire spelling, and its one owner.
export type NoticeSeverity = 'error' | 'info';

// The one wire every main-process notice reaches the user through. `source` is
// the key errsurface groups notices by; `message` is shown verbatim.
export interface ErrorEvent {
  source: string;
  message: string;
  severity: NoticeSeverity;
}

// The live panes whose tile another screen needs the preview of, the panes
// of the tiles the node's Needed names, which replaces the last set: each is
// watched for a change (WebviewRegistry.setNeeded).
export interface NeededArgs {
  paneIds: string[];
}
