// The renderer's only way to the native url-tile machinery in main, exposed as
// window.gridwell and called by client/wasm/webview_bridge.go. ipc.ts owns the
// channels and the payload shapes.
import { contextBridge, ipcRenderer } from 'electron';
import { CH, EV } from '../main/ipc';

// The main-to-renderer pushes, listener name → channel. EV in ipc.ts says what
// each one carries; nothing here reads a payload, because only
// client/wasm/webview_bridge.go does, through js.Value. This table is the one
// owner of the listener half of the bridge vocabulary, which
// webview-vocabulary.test.ts pins against the wasm's string literals.
const LISTENERS = {
  onFrame: EV.frame,
  onChanged: EV.changed,
  onNav: EV.nav,
  onPress: EV.press,
  onRightForward: EV.rightForward,
  onRightMoveForward: EV.rightMoveForward,
  onRightUpForward: EV.rightUpForward,
  onOpenBelow: EV.openBelow,
  onFreezeURL: EV.freezeUrl,
  onZoomKey: EV.zoomKey,
  onEscapeKey: EV.escapeKey,
  onViewGone: EV.viewGone,
  onError: EV.error,
  onPointer: EV.pointer,
} as const;

// A listener takes the callback and returns its unsubscribe.
type Subscribe = (cb: (ev: unknown) => void) => () => void;

function subscriber(channel: string): Subscribe {
  return (cb) => {
    const h = (_e: unknown, ev: unknown) => cb(ev);
    ipcRenderer.on(channel, h);
    return () => ipcRenderer.removeListener(channel, h);
  };
}

const listeners = Object.fromEntries(
  Object.entries(LISTENERS).map(([name, channel]) => [name, subscriber(channel)]),
) as Record<keyof typeof LISTENERS, Subscribe>;

// The renderer-to-main verbs, method name → channel, each invoked with the
// one payload ipc.ts declares for its channel. Like LISTENERS, this table is
// the one owner of its half of the bridge vocabulary, which
// webview-vocabulary.test.ts pins against the wasm's string literals.
const VERBS = {
  placeWebview: CH.place,
  setBounds: CH.setBounds,
  setHidden: CH.setHidden,
  // The tile's persisted content_zoom; main composes it with the min-width zoom.
  setZoom: CH.setZoom,
  // Hands a live view to another pane without a reload.
  moveWebview: CH.move,
  // The keyboard's owner; see KeyboardArgs.
  setKeyboard: CH.setKeyboard,
  // The gesture an onRightForward armed is over; see ForwardArgs.
  rightForwardEnded: CH.rightForwardEnded,
  // Whether a gesture is in flight; see GestureArgs.
  setGesture: CH.setGesture,
  removeWebview: CH.remove,
  // What removeWebview answers, the view kept live; a copy's source state.
  snapshotWebview: CH.snapshot,
  // What snapshotWebview answers, for a capture another screen needs.
  freshWebview: CH.fresh,
  goBack: CH.goBack,
  reload: CH.reload,
  // The bar circle's right-click over a live url, with no in-page context.
  showMenu: CH.showMenu,
  // A native menu of the choices the renderer declares, answering with the
  // chosen id or null. The renderer owns what the rows mean.
  showChoiceMenu: CH.choiceMenu,
  // Which live panes main's mirror pump captures; see MirroredArgs.
  setMirrored: CH.setMirrored,
  // Which live panes main watches for a change; see NeededArgs.
  setNeeded: CH.setNeeded,
  // Main's own trace half, handed to the node before a dump; see
  // TraceClient.handOver. Its args are bridgeVerb's and carry nothing.
  handOverTrace: CH.handOverTrace,
  // The orange box's edges over live url views while an agent holds the
  // screen; see AgentBoxArgs.
  setAgentBox: CH.setAgentBox,
  // An agent's pointer and keys into a live page; see AgentPointerArgs.
  agentPointer: CH.agentPointer,
  agentKeys: CH.agentKeys,
} as const;

// The verbs web/index.html's loader calls, outside the wasm, which
// webview-vocabulary.test.ts pins against the page.
const LOADER = {
  // The Go program ended; see ClientExitArgs.
  reportExit: CH.clientExit,
} as const;

const verbs = Object.fromEntries(
  Object.entries({ ...VERBS, ...LOADER }).map(([name, channel]) => [name, (args: unknown) => ipcRenderer.invoke(channel, args)]),
) as Record<keyof typeof VERBS | keyof typeof LOADER, (args: unknown) => Promise<unknown>>;

const api = {
  version: 1,
  // Which parts of the bridge this preload implements. caps.Derive reads it, so
  // exposing the bridge does not imply every native feature.
  caps: { liveUrl: true, choiceMenu: true, trace: true },

  ...verbs,
  ...listeners,
};

contextBridge.exposeInMainWorld('gridwell', api);
