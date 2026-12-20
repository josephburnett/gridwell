import { test } from 'node:test';
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import type { BaseWindow, WebContents, WebContentsView } from 'electron';
import { WebviewRegistry } from './webviews';
import { viewCreated } from './viewtrace';
import { FOCUS_SETTLE_MS } from './focusguard';
import type { ChangedEvent, ErrorEvent, FrameEvent, NavEvent, OpenBelowEvent, ViewGoneEvent, PointerReport, ViewPress } from './ipc';
import type { TraceEvent } from './trace';

// The registry against a fake view, for the paths the capture harness cannot
// stage on demand: a webContents that ends under the registry, a restore raced
// by a remove, and a view handed between panes.

// FakeWC is the slice of WebContents the registry touches. destroy() is what a
// page's window.close() does: 'destroyed', and then the view's webContents
// reads undefined.
// osHolder is the one webContents holding OS focus, as the OS keeps one.
let osHolder: FakeWC | null = null;

class FakeWC extends EventEmitter {
  url = '';
  loads = 0;
  focusCalls = 0;
  closed = 0;
  get focused(): boolean {
    return osHolder === this;
  }
  set focused(v: boolean) {
    if (v) osHolder = this;
    else if (osHolder === this) osHolder = null;
  }
  focus(): void {
    this.focusCalls++;
    this.focused = true;
  }
  // What capturePage answers; null is an empty frame.
  frame: Buffer | null = null;
  restoreRejects: ((err: Error) => void)[] = [];
  openHandler: ((d: { url: string }) => { action: string }) | null = null;
  setWindowOpenHandler(h: (d: { url: string }) => { action: string }): void {
    this.openHandler = h;
  }
  setZoomFactor(): void {}
  loadURL(u: string): Promise<void> {
    this.loads++;
    this.url = u;
    return Promise.resolve();
  }
  getURL(): string {
    return this.url;
  }
  getTitle(): string {
    return 'title';
  }
  isFocused(): boolean {
    return this.focused;
  }
  capturePage(): Promise<unknown> {
    const frame = this.frame;
    return Promise.resolve({ isEmpty: () => !frame, toJPEG: () => frame });
  }
  close(): void {
    this.closed++;
  }
  // The frame subscription's callback while one is armed; present() is the
  // page presenting a frame.
  subscriber: (() => void) | null = null;
  subscriptions = 0;
  beginFrameSubscription(_onlyDirty: boolean, cb: () => void): void {
    this.subscriptions++;
    this.subscriber = cb;
  }
  endFrameSubscription(): void {
    this.subscriber = null;
  }
  present(): void {
    this.subscriber?.();
  }
  // What sendInputEvent was given; a fake page's input-event fires within the
  // call, as Chromium's does.
  sent: { type: string }[] = [];
  sendInputEvent(ev: { type: string }): void {
    this.sent.push(ev);
    this.emit('input-event', {}, ev);
  }
  navigationHistory = {
    restore: (): Promise<void> =>
      new Promise((_resolve, reject) => {
        this.restoreRejects.push(reject);
      }),
    getAllEntries: () => [],
    getActiveIndex: () => 0,
    canGoBack: () => false,
    canGoForward: () => false,
  };
}

class FakeView {
  webContents: FakeWC | undefined = new FakeWC();
  bounds = { x: 0, y: 0, width: 0, height: 0 };
  setBounds(b: { x: number; y: number; width: number; height: number }): void {
    this.bounds = b;
  }
  getBounds() {
    return this.bounds;
  }
  destroy(): void {
    const wc = this.webContents!;
    wc.emit('destroyed');
    this.webContents = undefined;
  }
}

interface Rig {
  reg: WebviewRegistry;
  views: FakeView[];
  errors: ErrorEvent[];
  gone: ViewGoneEvent[];
  navs: NavEvent[];
  root: FakeWC;
  winFocused: { now: boolean };
  focusWindow: () => void;
  escapes: string[];
  children: Set<FakeView>;
  records: TraceEvent[];
  below: OpenBelowEvent[];
  presses: ViewPress[];
  frames: FrameEvent[];
  pointers: PointerReport[];
  changed: ChangedEvent[];
  quit: { now: boolean };
  win: { destroyed: boolean; contentView: { removeChildView: (v: FakeView) => void } };
}

function rig(): Rig {
  const views: FakeView[] = [];
  const errors: ErrorEvent[] = [];
  const gone: ViewGoneEvent[] = [];
  const navs: NavEvent[] = [];
  osHolder = null;
  const root = new FakeWC();
  const winFocused = { now: true };
  const winFocus: (() => void)[] = [];
  const escapes: string[] = [];
  const children = new Set<FakeView>();
  const records: TraceEvent[] = [];
  const below: OpenBelowEvent[] = [];
  const presses: ViewPress[] = [];
  const frames: FrameEvent[] = [];
  const pointers: PointerReport[] = [];
  const changed: ChangedEvent[] = [];
  const quit = { now: false };
  const contentView = {
    addChildView: (v: FakeView) => children.add(v),
    removeChildView: (v: FakeView) => children.delete(v),
  };
  // A destroyed window throws on every read, as Electron's does.
  const state = { destroyed: false };
  const win = {
    get destroyed() {
      return state.destroyed;
    },
    set destroyed(v: boolean) {
      state.destroyed = v;
    },
    isDestroyed: () => state.destroyed,
    get contentView() {
      if (state.destroyed) throw new TypeError('Object has been destroyed');
      return contentView;
    },
    setFullScreen: () => {},
    isFullScreen: () => false,
    getContentBounds: () => ({ x: 100, y: 50, width: 800, height: 600 }),
    isFocused: () => winFocused.now,
    on: (ev: string, fn: () => void) => {
      if (ev === 'focus') winFocus.push(fn);
    },
  } as unknown as BaseWindow;
  const reg = new WebviewRegistry(
    win,
    root as unknown as WebContents,
    {
      onError: (ev) => errors.push(ev),
      onViewGone: (ev) => gone.push(ev),
      onNav: (ev) => navs.push(ev),
      onEscapeKey: (ev) => escapes.push(ev.paneId),
      onOpenBelow: (ev) => below.push(ev),
      onPress: (ev) => presses.push(ev),
      onFrame: (ev) => frames.push(ev),
      onPointer: (ev) => pointers.push(ev),
      onChanged: (ev) => changed.push(ev),
      quitting: () => quit.now,
    },
    () => {
      const v = new FakeView();
      views.push(v);
      return v as unknown as WebContentsView;
    },
    (ev) => records.push(ev),
  );
  const focusWindow = () => {
    winFocused.now = true;
    for (const fn of winFocus) fn();
  };
  return { reg, views, errors, gone, navs, root, winFocused, focusWindow, escapes, children, records, below, presses, frames, pointers, changed, quit, win: win as unknown as Rig['win'] };
}

const BOUNDS = { x: 10, y: 20, width: 400, height: 300 };

function kinds(r: Rig, kind: string): TraceEvent[] {
  return r.records.filter((ev) => ev.kind === kind);
}

test('a page that closes itself retires its entry: one notice, the renderer told, nothing throws', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://accounts.example/signinclose', BOUNDS, 0, '', false, 3);
  const view = r.views[0];

  view.destroy();

  assert.equal(r.reg.has('p1'), false, 'the entry outlived its view');
  assert.deepEqual(r.gone, [{ paneId: 'p1', tileId: 'u1/7', gen: 3 }], 'the renderer was not told the view ended');
  assert.equal(r.children.has(view), false, 'the dead view is still attached over the pane');
  assert.equal(r.errors.length, 1, `want one notice, got ${JSON.stringify(r.errors)}`);
  assert.match(r.errors[0].message, /closed itself/);
  assert.equal(r.errors[0].severity, 'info');

  // Everything the renderer and the mirror pump still send for the pane.
  assert.equal(await r.reg.capture('p1'), '');
  await r.reg.mirror('p1');
  r.reg.setBounds('p1', { ...BOUNDS, width: 500 });
  r.reg.setHidden('p1', true);
  r.reg.setZoom('p1', 1.5);
  r.reg.goBack('p1');
  r.reg.reload('p1', 'https://accounts.example/signinclose');
  const freeze = await r.reg.remove('p1');
  assert.deepEqual(freeze, { jpegBase64: '', url: '', title: '', history: '' });
  assert.equal(r.errors.length, 1, `the calls after the end raised more notices: ${JSON.stringify(r.errors)}`);
  assert.equal(r.gone.length, 1);
});

test('a view whose renderer died is retired like one that closed: one notice, the renderer told, the page closed', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://example.com/', BOUNDS, 0, '', false, 4);
  const view = r.views[0];
  const wc = view.webContents!;
  // Closing a crashed webContents destroys it, which must not announce twice.
  wc.close = () => {
    wc.closed++;
    view.destroy();
  };

  wc.emit('render-process-gone', {}, { reason: 'crashed', exitCode: 133 });

  assert.equal(r.reg.has('p1'), false, 'the entry outlived its renderer');
  assert.deepEqual(r.gone, [{ paneId: 'p1', tileId: 'u1/7', gen: 4 }], 'the renderer was not told the view ended');
  assert.equal(r.children.has(view), false, 'the dead view is still attached over the pane');
  assert.equal(wc.closed, 1, 'the crashed webContents was left open');
  assert.deepEqual(
    r.errors.map((e) => `${e.severity}: ${e.message}`),
    ['error: page crashed (crashed): https://example.com/'],
  );
  const freeze = await r.reg.remove('p1');
  assert.deepEqual(freeze, { jpegBase64: '', url: '', title: '', history: '' });
  assert.equal(r.gone.length, 1);
  assert.equal(r.errors.length, 1);
});

test('a crash notice names the page from the address main holds, not the dead renderer', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://example.com/', BOUNDS);
  const wc = r.views[0].webContents!;
  wc.url = 'https://example.com/second';
  wc.emit('did-navigate');
  // A crashed renderer answers getURL() with nothing (seen on CI).
  wc.url = '';
  wc.emit('render-process-gone', {}, { reason: 'crashed', exitCode: 133 });
  assert.deepEqual(
    r.errors.map((e) => `${e.severity}: ${e.message}`),
    ['error: page crashed (crashed): https://example.com/second'],
  );
});

test('a renderer that dies under remove() is remove()\'s to report', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://example.com/', BOUNDS);
  const wc = r.views[0].webContents!;
  wc.close = () => {
    wc.emit('render-process-gone', {}, { reason: 'killed', exitCode: 9 });
  };
  await r.reg.remove('p1');
  assert.deepEqual(r.gone, []);
  assert.deepEqual(r.errors, []);
});

test('a remove after its window is destroyed, as at quit, closes the page and says nothing', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://example.com/', BOUNDS);
  const wc = r.views[0].webContents!;
  r.win.destroyed = true;

  await r.reg.removeAll();

  assert.equal(wc.closed, 1, 'the page outlived its window');
  assert.deepEqual(r.errors, []);
});

test('a page that closes itself while remove() captures it ends the remove quietly', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://example.com/', BOUNDS);
  const view = r.views[0];
  view.webContents!.capturePage = () => {
    view.destroy();
    return Promise.resolve({ isEmpty: () => true, toJPEG: () => null });
  };

  await r.reg.remove('p1');

  assert.equal(r.children.has(view), false);
  assert.deepEqual(r.gone, []);
});

test('a detach that fails on a live window is told, and the page still closes', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://example.com/', BOUNDS);
  const wc = r.views[0].webContents!;
  r.win.contentView.removeChildView = () => {
    throw new Error('detach refused');
  };

  await r.reg.remove('p1');

  assert.equal(wc.closed, 1, 'a failed detach left the page running');
  assert.equal(r.errors.length, 1, JSON.stringify(r.errors));
  assert.match(r.errors[0].message, /failed to detach live view.*detach refused/);
});

test('the registry closing a view itself is not a page that closed itself', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://example.com/', BOUNDS);
  const view = r.views[0];
  const wc = view.webContents!;
  wc.close = () => view.destroy();

  await r.reg.remove('p1');

  assert.deepEqual(r.gone, [], 'remove() announced its own close as a view gone');
  assert.deepEqual(r.errors, []);
});

// A back-stack two entries deep whose active entry is the address, so place()
// restores it rather than loading.
const SLACK = 'https://app.slack.com/client';
const STACK = JSON.stringify({ index: 1, entries: [{ url: 'https://app.slack.com/', title: 'a' }, { url: SLACK, title: 'b' }] });
const settle = () => new Promise((r) => setImmediate(r));

test('a restore cut short by the view going away is not a refused back-stack', async () => {
  const r = rig();
  await r.reg.place('w1:p327', 'u1/9', SLACK, BOUNDS, 0, STACK);
  const wc = r.views[0].webContents!;
  assert.equal(wc.restoreRejects.length, 1, 'place did not restore the stack');

  // The takeover shape: the view is removed while its restore is in flight.
  await r.reg.remove('w1:p327');
  wc.restoreRejects[0](new Error(`ERR_FAILED (-2) loading '${SLACK}'`));
  await settle();

  assert.deepEqual(r.errors, [], 'a restore the registry cut short was reported as refused');
});

test('a live view whose stack Chromium refuses is still reported', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, STACK);
  r.views[0].webContents!.restoreRejects[0](new Error(`ERR_FAILED (-2) loading '${SLACK}'`));
  await settle();

  assert.equal(r.errors.length, 1);
  assert.match(r.errors[0].message, /^pane p1: stored back-stack refused \(ERR_FAILED/);
});

test('a move re-keys the view onto the new pane: its bounds, no reload, and every event under the new id', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, '', false);
  const view = r.views[0];
  const wc = view.webContents!;

  r.reg.move('p1', 'w1:p1', { x: 100.4, y: 50, width: 600, height: 400 }, false);

  assert.equal(r.views.length, 1, 'a move made a second view');
  assert.equal(wc.loads, 1, 'a move reloaded the page');
  assert.equal(wc.closed, 0, 'a move closed the page');
  assert.ok(r.children.has(view));
  assert.deepEqual(r.reg.paneIds(), ['w1:p1']);
  assert.equal(r.reg.tileIdFor('w1:p1'), 'u1/9');
  assert.deepEqual(view.bounds, { x: 100, y: 50, width: 600, height: 400 });

  // The old id answers nothing, so a mirror or a bounds meant for it is a no-op.
  assert.equal(r.reg.has('p1'), false);
  r.reg.setBounds('p1', BOUNDS);
  assert.deepEqual(view.bounds, { x: 100, y: 50, width: 600, height: 400 }, 'the old pane still moved the view');
  assert.equal(await r.reg.capture('p1'), '');

  // What the page does next is the new pane's.
  wc.url = 'https://app.slack.com/client/C1';
  wc.emit('did-navigate');
  assert.equal(r.navs.at(-1)?.paneId, 'w1:p1');
  assert.deepEqual(r.errors, []);

  const freeze = await r.reg.remove('w1:p1');
  assert.equal(freeze.url, 'https://app.slack.com/client/C1');
  assert.equal(wc.closed, 1);
});

test('a move onto a pane still holding a view replaces it as a place does: one notice, that view closed', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  await r.reg.place('p2', 'u1/8', SLACK, BOUNDS);
  const [moved, displaced] = r.views;

  r.reg.move('p1', 'p2', BOUNDS, false);
  await settle();

  assert.deepEqual(r.reg.paneIds(), ['p2']);
  assert.equal(r.reg.tileIdFor('p2'), 'u1/9');
  assert.ok(r.children.has(moved));
  assert.ok(!r.children.has(displaced), 'the displaced view still paints over the pane');
  assert.equal(displaced.webContents!.closed, 1, 'the displaced view was left open');
  assert.deepEqual(
    r.errors.map((e) => e.message),
    ['pane p2: live view replaced (u1/8 → u1/9) without a close; its final frame is lost'],
  );
});

test('paneOf names the pane a live view serves, after a move too, and no pane for any other webContents', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  const wc = r.views[0].webContents! as unknown as WebContents;
  assert.equal(r.reg.paneOf(wc), 'p1');
  assert.equal(r.reg.paneOf(r.root as unknown as WebContents), undefined, 'the root is no live view');
  r.reg.move('p1', 'w1:p1', BOUNDS, false);
  assert.equal(r.reg.paneOf(wc), 'w1:p1');
  await r.reg.remove('w1:p1');
  assert.equal(r.reg.paneOf(wc), undefined, 'a removed view serves no pane');
});

test('a move into a hidden pane parks the view at the size it had, and one with no bounds keeps them', async () => {
  const r = rig();
  await r.reg.place('w1:p1', 'u1/9', SLACK, BOUNDS);
  const view = r.views[0];

  r.reg.move('w1:p1', 'p1', undefined, true);

  assert.ok(view.bounds.x < -1000, 'a hidden move left the view on screen');
  assert.equal(view.bounds.width, BOUNDS.width, 'a move with no bounds resized the page');
  r.reg.setHidden('p1', false);
  assert.deepEqual(view.bounds, BOUNDS, 'the next show put it back where it was');
});

// A gesture's preview draws where the view sat, so a capture that answers late
// (Joe, 2026-12-04) must not hold the view over it.
test('a park moves the view off screen at once and still sends the frame it asked for while on screen', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  const view = r.views[0];
  const wc = view.webContents!;
  let answer: (v: unknown) => void = () => {};
  let askedAt: unknown;
  wc.capturePage = () => {
    askedAt = { ...view.bounds };
    return new Promise((resolve) => (answer = resolve));
  };
  r.reg.setHidden('p1', true);
  assert.deepEqual(askedAt, BOUNDS, 'the frame was asked for after the view left the pane');
  assert.ok(view.bounds.x < -1000, 'the park waited on its frame');
  answer({ isEmpty: () => false, toJPEG: () => Buffer.from('jpeg') });
  await settle();
  await settle();
  assert.deepEqual(r.frames.map((f) => [f.paneId, f.tileId]), [['p1', 'u1/9']], 'the park sent no frame');
  // A dump says how long the pane drew an older preview where the view was.
  const parked = kinds(r, 'park-frame');
  assert.equal(parked.length, 1);
  assert.equal(parked[0].kv?.view, 'p1');
  assert.ok(Number(parked[0].kv?.ms) >= 0, `ms ${parked[0].kv?.ms}`);
});

const applied = (r: Rig) => kinds(r, 'keyboard').map((ev) => ({ view: ev.kv?.view, cause: ev.msg, took: ev.kv?.took }));
const settle2 = () => new Promise((res) => setTimeout(res, FOCUS_SETTLE_MS * 2 + 30));

test('the owner told takes OS focus, and a pane holding no view is the root\'s', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  r.reg.setKeyboard('p1');
  assert.equal(r.views[0].webContents!.focused, true);
  r.reg.setKeyboard('p2');
  assert.equal(r.root.focused, true, 'a pane with no view here is the root\'s');
  assert.deepEqual(applied(r).slice(-2), [
    { view: 'p1', cause: 'told', took: 'true' },
    { view: '', cause: 'told', took: 'true' },
  ]);
  const calls = r.root.focusCalls;
  r.reg.setKeyboard('p2');
  assert.equal(r.root.focusCalls, calls, 'an owner that holds OS focus is not focused again');
});

test('an owner told while the window is not focused raises nothing, and the window\'s focus applies it', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  r.winFocused.now = false;
  r.reg.setKeyboard('p1');
  assert.equal(r.views[0].webContents!.focusCalls, 0, 'focusing a webContents raises its window');
  r.focusWindow();
  await new Promise((res) => setImmediate(res));
  assert.equal(r.views[0].webContents!.focused, true);
  assert.deepEqual(applied(r).at(-1), { view: 'p1', cause: 'window', took: 'true' });
});

test('a view holding OS focus moved to a pane the owner does not name gives the root the keyboard', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  r.views[0].webContents!.focused = true;
  r.reg.move('p1', 'w1:p1', BOUNDS, false);
  assert.equal(r.root.focused, true);
  assert.deepEqual(applied(r).at(-1), { view: '', cause: 'move', took: 'true' });
});

test("the owner's view removed while it holds OS focus leaves the root holding it", async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  r.reg.setKeyboard('p1');
  await r.reg.remove('p1');
  assert.equal(r.root.focused, true);
  assert.deepEqual(applied(r).at(-1), { view: '', cause: 'remove', took: 'true' });
});

// A keystroke that went to the wrong surface reads in a dump as a grab the
// guard took back.
test('a grab by a view the owner does not name is taken back at the settle and traced', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  r.records.length = 0;
  const wc = r.views[0].webContents!;
  wc.focused = true;
  wc.emit('focus');
  assert.equal(wc.focused, true, 'nothing is decided at the focus event');
  await settle2();
  assert.equal(r.root.focused, true);
  assert.deepEqual(applied(r), [{ view: '', cause: 'steal:settle', took: 'true' }], 'taken back once, the confirmation finding nothing');
});

test('a grab with a press behind it is the user\'s, the root\'s included', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  r.reg.setKeyboard('p1');
  r.records.length = 0;
  r.root.focused = true;
  r.root.emit('focus');
  r.root.emit('input-event', {}, { type: 'mouseDown' });
  await settle2();
  assert.equal(r.root.focused, true, 'a press on the root is the user\'s');
  assert.deepEqual(applied(r), []);
  r.root.emit('focus');
  await settle2();
  assert.equal(r.views[0].webContents!.focused, true, 'a root grab with no press gives the owner its view back');
});

test('a view that ends with its focus settle armed drops the settle with its entry', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  r.records.length = 0;
  const wc = r.views[0].webContents!;
  wc.focused = true;
  wc.emit('focus');
  r.views[0].destroy();
  await settle2();
  assert.deepEqual(applied(r).filter((a) => a.cause.startsWith('steal')), [], 'a settle armed for a retired view still ran');
});

// The view takes every press over it, so main names the pane and the point of
// each, whatever frame of the page it landed in.
test('every press over a live view names the pane it serves now and the canvas point', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, '', false);
  const wc = r.views[0].webContents!;
  wc.emit('input-event', {}, { type: 'mouseUp', button: 'right', globalX: 110, globalY: 60 });
  wc.emit('input-event', {}, { type: 'mouseMove', globalX: 110, globalY: 60 });
  wc.emit('input-event', {}, { type: 'mouseWheel', globalX: 110, globalY: 60 });
  assert.deepEqual(r.presses, [], 'a release, a move or a wheel is not a press');
  wc.emit('input-event', {}, { type: 'mouseDown', button: 'left', globalX: 110, globalY: 60 });
  wc.emit('input-event', {}, { type: 'mouseDown', button: 'middle', globalX: 120, globalY: 70 });
  r.reg.move('p1', 'p2', BOUNDS, false);
  wc.emit('input-event', {}, { type: 'mouseDown', button: 'right', globalX: 130, globalY: 80 });
  wc.emit('input-event', {}, { type: 'touchStart' });
  assert.deepEqual(r.presses, [
    { paneId: 'p1', button: 0, x: 10, y: 10, buttons: 7 },
    { paneId: 'p1', button: 1, x: 20, y: 20, buttons: 7 },
    { paneId: 'p2', button: 2, x: 30, y: 30, buttons: 7 },
    { paneId: 'p2', button: 0 },
  ]);
});

// A gesture's release can be lost, and a live view is a surface that can hear
// the pointer after it, so while a gesture is in flight every view's move,
// entry and release goes to the renderer with the buttons it holds. A press
// goes as a press; a leave says nothing of the pointer.
test('a view reports the pointer only while a gesture is in flight', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, '', false);
  const wc = r.views[0].webContents!;
  wc.emit('input-event', {}, { type: 'mouseMove', button: 'none', globalX: 110, globalY: 60 });
  assert.deepEqual(r.pointers, [], 'reported with nothing in flight');
  r.reg.setGesture(true);
  wc.emit('input-event', {}, { type: 'mouseMove', button: 'right', globalX: 130, globalY: 80 });
  wc.emit('input-event', {}, { type: 'mouseLeave', button: 'right', globalX: 140, globalY: 80 });
  wc.emit('input-event', {}, { type: 'mouseUp', button: 'right', globalX: 150, globalY: 80 });
  wc.emit('input-event', {}, { type: 'mouseDown', button: 'left', globalX: 150, globalY: 80 });
  wc.emit('input-event', {}, { type: 'mouseWheel', globalX: 150, globalY: 80 });
  assert.deepEqual(r.pointers, [
    { x: 30, y: 30, buttons: 2 },
    { x: 50, y: 30, buttons: 5 },
  ]);
  assert.deepEqual(r.presses, [{ paneId: 'p1', button: 0, x: 50, y: 30, buttons: 7 }]);
  r.reg.setGesture(false);
  wc.emit('input-event', {}, { type: 'mouseMove', button: 'none', globalX: 110, globalY: 60 });
  assert.equal(r.pointers.length, 2, 'reported after the gesture ended');
});

// A forwarded drag begins at the pointer as the view last heard it, which a
// press in a frame with its own widget leaves unknown: input-event hears none
// of that frame.
test('pointerOf is the view\'s last report, unknown after a press input-event did not hear', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  const wc = r.views[0].webContents!;
  assert.equal(r.reg.pointerOf(wc as unknown as WebContents), undefined);
  wc.emit('input-event', {}, { type: 'mouseDown', button: 'right', globalX: 130, globalY: 80 });
  wc.emit('input-event', {}, { type: 'mouseUp', button: 'right', globalX: 150, globalY: 80 });
  wc.emit('input-event', {}, { type: 'mouseLeave', button: 'none', globalX: 160, globalY: 80 });
  assert.deepEqual(r.reg.pointerOf(wc as unknown as WebContents), { x: 50, y: 30, buttons: 5 });
  assert.equal(r.reg.pointerOf({} as WebContents), undefined, 'a webContents that is no view');
  r.reg.heardInFrame(wc as unknown as WebContents, [8, 7], { button: 2, sx: 120, sy: 70 });
  assert.equal(r.reg.pointerOf(wc as unknown as WebContents), undefined);
});

// input-event hears the main frame's widget alone; a frame in another process
// than its parent tells its own presses, which count as the user's for the
// focus guard.
test('a press a frame with its own widget tells lands on the pane and is a press', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  const wc = r.views[0].webContents!;
  r.reg.heardInFrame(wc as unknown as WebContents, [7, 7], { button: 0, sx: 110, sy: 60 });
  assert.deepEqual(r.presses, [], 'a frame in the main widget was heard by input-event');
  r.reg.heardInFrame({} as WebContents, [8, 7], { button: 0, sx: 110, sy: 60 });
  assert.deepEqual(r.presses, [], 'no live view sent it');
  r.reg.heardInFrame(wc as unknown as WebContents, [8, 7], { button: 1, sx: 120, sy: 70 });
  assert.deepEqual(r.presses, [{ paneId: 'p1', button: 1, x: 20, y: 20 }]);
  wc.focused = true;
  wc.emit('focus');
  r.reg.heardInFrame(wc as unknown as WebContents, [8, 7], { button: 0, sx: 110, sy: 60 });
  await settle2();
  assert.deepEqual(applied(r).filter((a) => a.cause.startsWith('steal')), [], "the frame's press makes the grab the user's");
});

// A key event as before-input-event hands it, with the prevented flag a
// relay sets.
function keyDown(wc: FakeWC, key: string): boolean {
  let prevented = false;
  wc.emit('before-input-event', { preventDefault: () => (prevented = true) }, { type: 'keyDown', key });
  return prevented;
}

test('a parked view hands Esc to the renderer; a shown one keeps it for its page', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, '', false);
  const wc = r.views[0].webContents!;

  assert.equal(keyDown(wc, 'Escape'), false, 'a shown view gave its page\'s Esc away');
  assert.deepEqual(r.escapes, []);

  r.reg.setHidden('p1', true);
  assert.equal(keyDown(wc, 'Escape'), true, 'a parked view let its offscreen page take Esc');
  assert.equal(keyDown(wc, 'a'), false, 'a parked view took a key that is not Esc');
  assert.deepEqual(r.escapes, ['p1']);
  assert.equal(r.reg.escapeRelays, 1);
});

test('a reload loads the address again in the same view, and a pane with no view ignores it', async () => {
  const r = rig();
  const page = 'http://127.0.0.1:1/content/tok/p%2F~dA/';
  await r.reg.place('p1', 'p/~dA', page, BOUNDS, 0, '', false);
  const wc = r.views[0].webContents!;

  r.reg.reload('p1', page);
  r.reg.reload('p2', page);

  assert.equal(r.views.length, 1, 'a reload made a second view');
  assert.equal(wc.loads, 2, 'the page did not load again');
  assert.equal(wc.url, page);
  assert.equal(wc.closed, 0, 'a reload closed the page');
  assert.deepEqual(r.errors, []);
});

test('a move from a pane that holds no view is refused', async () => {
  const r = rig();
  assert.throws(() => r.reg.move('p1', 'w1:p1', BOUNDS, false), /no live view to move/);
});

test('a restore on a moved view belongs to the view: a refusal reports under the new pane', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, STACK);
  r.reg.move('p1', 'w1:p1', BOUNDS, false);
  r.views[0].webContents!.restoreRejects[0](new Error(`ERR_FAILED (-2) loading '${SLACK}'`));
  await settle();
  assert.equal(r.errors.length, 1);
  assert.match(r.errors[0].message, /^pane w1:p1: stored back-stack refused/);
});

test('a gone event names the view by the gen it was placed with, which a move keeps', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, '', false, 1);
  const first = r.views[0];
  await r.reg.remove('p1');
  // The same tile live again in the same pane: only the gen tells the views apart.
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, '', false, 2);
  r.reg.move('p1', 'w1:p1', BOUNDS, false);

  first.webContents!.emit('destroyed');
  assert.deepEqual(r.gone, [], 'the removed view announced an end');

  r.views[1].destroy();
  assert.deepEqual(r.gone, [{ paneId: 'w1:p1', tileId: 'u1/9', gen: 2 }]);
});

test('a mirror that stops capturing is reported once, and its recovery once', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  const wc = r.views[0].webContents!;
  const frame = { isEmpty: () => false, toJPEG: () => Buffer.from('jpeg') };
  wc.capturePage = () => Promise.resolve(frame);
  assert.notEqual(await r.reg.capture('p1'), '');

  wc.capturePage = () => Promise.reject(new Error('GPU process gone'));
  for (let i = 0; i < 3; i++) assert.equal(await r.reg.capture('p1'), '');
  wc.capturePage = () => Promise.resolve(frame);
  assert.notEqual(await r.reg.capture('p1'), '');
  assert.notEqual(await r.reg.capture('p1'), '');

  assert.deepEqual(
    r.errors.map((e) => `${e.severity}: ${e.message}`),
    [
      'error: pane p1: mirror capture failing: capturePage failed: Error: GPU process gone',
      'info: pane p1: mirror capture recovered after 3 failed captures',
    ],
  );
});

// A capture is of one entry, so a move or a place while it is taken cannot
// file its frame, or its notice, under another tile or pane.
test('a frame taken while its view moves is filed under the tile it shows, never the next one on the old pane', async () => {
  const r = rig();
  await r.reg.place('A', 'T1', SLACK, BOUNDS);
  const wc = r.views[0].webContents!;
  let settle: (v: unknown) => void = () => {};
  wc.capturePage = () => new Promise((resolve) => (settle = resolve));
  const mirrored = r.reg.mirror('A');
  r.reg.move('A', 'B', BOUNDS, false);
  await r.reg.place('A', 'T2', 'https://example.com/', BOUNDS);
  settle({ isEmpty: () => false, toJPEG: () => Buffer.from('jpeg') });
  await mirrored;
  assert.deepEqual(r.frames.map((f) => [f.paneId, f.tileId]), [['B', 'T1']], 'T1 frame filed under the wrong pane or tile');
});

test('a capture failing across a move names the pane its view is on', async () => {
  const r = rig();
  await r.reg.place('A', 'T1', SLACK, BOUNDS);
  const wc = r.views[0].webContents!;
  wc.capturePage = () => Promise.resolve({ isEmpty: () => false, toJPEG: () => Buffer.from('jpeg') });
  await r.reg.capture('A');
  wc.capturePage = () => Promise.reject(new Error('GPU process gone'));
  await r.reg.capture('A');
  let fail: (e: Error) => void = () => {};
  wc.capturePage = () => new Promise((_resolve, reject) => (fail = reject));
  const third = r.reg.capture('A');
  r.reg.move('A', 'B', BOUNDS, false);
  fail(new Error('GPU process gone'));
  await third;
  assert.deepEqual(r.errors.map((e) => e.message), ['pane B: mirror capture failing: capturePage failed: Error: GPU process gone']);
});

// The registry is one owner, so its notices and its trace records name it with
// one word: the notice row's source is the record's origin and src.
test('a registry notice names the owner its trace records do', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://x.test/', BOUNDS);
  await r.reg.place('p1', 'u1/8', 'https://y.test/', BOUNDS);
  assert.equal(r.errors.length, 1, `want the replace notice, got ${JSON.stringify(r.errors)}`);
  assert.equal(r.errors[0].source, `electron:${viewCreated('p1', 'u1/7', '').src}`);
});

// A dump that shows a view gone has to say whether its page closed itself or
// its renderer died, because the two are different bugs.
test('a gone record says why the view ended', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://x.test/', BOUNDS);
  r.views[0].webContents!.emit('render-process-gone', {}, { reason: 'oom', exitCode: 9 });
  await r.reg.place('p2', 'u1/8', 'https://y.test/', BOUNDS);
  r.views[1].destroy();
  assert.deepEqual(
    kinds(r, 'gone').map((ev) => [ev.kv?.view, ev.kv?.reason]),
    [['p1', 'oom'], ['p2', 'closed']],
  );
});

// A tile whose preview did not update after an ascent is read from whether the
// close took a frame.
test('a snapshot answers what a remove would and leaves the view live', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://x.test/', BOUNDS);
  r.views[0].webContents!.frame = Buffer.from('jpegbytes');
  const snap = await r.reg.snapshot('p1');
  assert.deepEqual(snap, { url: 'https://x.test/', title: 'title', history: '', jpegBase64: Buffer.from('jpegbytes').toString('base64') });
  assert.equal(r.views[0].webContents!.closed, 0, 'the view was closed');
  assert.ok(r.children.has(r.views[0]), 'the view was detached');
  assert.deepEqual(kinds(r, 'destroy'), []);
  assert.deepEqual(await r.reg.snapshot('p2'), { jpegBase64: '', url: '', title: '', history: '' });
  assert.deepEqual(await r.reg.remove('p1'), snap);
});

test('a destroy record says how big a preview the close took', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://x.test/', BOUNDS);
  r.views[0].webContents!.frame = Buffer.from('jpegbytes');
  await r.reg.remove('p1');
  await r.reg.place('p2', 'u1/8', 'https://y.test/', BOUNDS);
  await r.reg.remove('p2');
  assert.deepEqual(
    kinds(r, 'destroy').map((ev) => [ev.kv?.view, ev.kv?.frame]),
    [['p1', '9'], ['p2', '0']],
  );
});

// A pane showing a page other than the one it was left on is read from whether
// the view restored its back-stack or loaded the address.
test('a new view says whether it restored its back-stack or loaded the address', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, STACK);
  await r.reg.place('p2', 'u1/8', 'https://y.test/', BOUNDS);
  assert.deepEqual(
    kinds(r, 'revive').map((ev) => [ev.kv?.view, ev.kv?.how, ev.msg]),
    [['p1', 'restore', SLACK], ['p2', 'load', 'https://y.test/']],
  );
});

// An address change inside a page fires no load, so without its own record a
// dump shows the view on the address it loaded.
test('an in-page navigation that moves the main frame address is traced once', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', 'https://x.test/', BOUNDS);
  const wc = r.views[0].webContents!;
  wc.url = 'https://x.test/#b';
  wc.emit('did-navigate-in-page', {}, 'https://x.test/#b', true);
  wc.emit('did-navigate-in-page', {}, 'https://x.test/#b', true);
  wc.emit('did-navigate-in-page', {}, 'https://frame.test/#c', false);
  assert.deepEqual(
    kinds(r, 'nav-page').map((ev) => [ev.kv?.view, ev.msg]),
    [['p1', 'https://x.test/#b']],
  );
  assert.equal(r.navs.length, 3, 'the renderer still hears every in-page event');
});

// A link that did nothing reads in a dump as an open the registry denied, or
// one it sent to a split below. An address that is page content keeps only
// its scheme.
test('every window.open a view asks for is denied and traced, with whether it went below', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', 'https://x.test/', BOUNDS);
  const open = r.views[0].webContents!.openHandler!;
  assert.equal(open({ url: 'https://y.test/' }).action, 'deny');
  assert.equal(open({ url: 'data:text/html,<p>secret</p>' }).action, 'deny');
  assert.deepEqual(
    kinds(r, 'open').map((ev) => [ev.kv?.view, ev.kv?.below, ev.msg]),
    [['p1', 'true', 'https://y.test/'], ['p1', 'false', 'data:']],
  );
});

// An agent's press goes into the page on its pane, and main hears it as the
// agent's: it names the pane, as any press does, and marks itself, so the
// renderer takes nothing back. A hand's press heard on the page carries no
// mark, and takes the agent's button, so a cancel then lets nothing go.
test("an agent's press is injected into its page and heard as the agent's; a hand's press is not", async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  const wc = r.views[0].webContents!;
  const at = { paneId: 'p1', x: 60, y: 70, button: 0, buttons: 1, modifiers: [] };
  assert.equal(r.reg.agentPointer({ ...at, kind: 'down' }), '');
  assert.deepEqual(wc.sent.map((e) => e.type), ['mouseDown']);
  assert.deepEqual(r.presses, [{ paneId: 'p1', button: 0, x: 60, y: 70, buttons: 7, agent: true }]);
  assert.equal(r.reg.agentHolds(wc as unknown as WebContents), true);
  assert.equal(r.reg.agentPointer({ ...at, kind: 'move', x: 900 }), '', 'a held press moves off its page');

  wc.emit('input-event', {}, { type: 'mouseDown', button: 'left', globalX: 160, globalY: 120 });
  assert.equal(r.presses[1].agent, undefined, "a hand's press was marked the agent's");
  assert.equal(r.reg.agentHolds(wc as unknown as WebContents), false, "the hand's press left the agent's button held");
  assert.equal(r.reg.agentPointer({ ...at, kind: 'cancel' }), '');
  assert.deepEqual(wc.sent.map((e) => e.type), ['mouseDown', 'mouseMove'], "a cancel let go of the hand's press");
  assert.match(r.reg.agentPointer({ ...at, kind: 'up', buttons: 0 }), /no press of the agent's/);
});

test("an agent's press cancelled lets go where its last step was", async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  const wc = r.views[0].webContents!;
  const at = { paneId: 'p1', x: 60, y: 70, button: 2, buttons: 2, modifiers: [] };
  r.reg.agentPointer({ ...at, kind: 'down' });
  r.reg.agentPointer({ ...at, kind: 'move', x: 200, button: 2 });
  assert.equal(r.reg.agentPointer({ paneId: 'p1', kind: 'cancel', x: 0, y: 0, button: 0, buttons: 0, modifiers: [] }), '');
  const up = wc.sent[2] as { type: string; x: number; button: string };
  assert.deepEqual([up.type, up.x, up.button], ['mouseUp', 190, 'right']);
  assert.equal(r.reg.agentHolds(wc as unknown as WebContents), false);
});

// The root's webContents holds no entry, so no injection reaches the page's
// own controls, the take-over popup and the box's label among them; a parked
// page takes none either.
test("no agent's input reaches the root's webContents or a parked page", async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS, 0, '', true);
  r.reg.setKeyboard('p1');
  const at = { x: 60, y: 70, button: 0, buttons: 1, modifiers: [] };
  for (const paneId of ['', 'root', 'p2']) {
    assert.match(r.reg.agentPointer({ ...at, paneId, kind: 'down' }), /shows no live page/);
    assert.match(r.reg.agentKeys({ paneId, keys: [{ key: 'a', modifiers: [], typed: 'a' }] }), /shows no live page/);
  }
  assert.match(r.reg.agentPointer({ ...at, paneId: 'p1', kind: 'down' }), /parked/);
  assert.match(r.reg.agentKeys({ paneId: 'p1', keys: [{ key: 'a', modifiers: [], typed: 'a' }] }), /parked/);
  assert.deepEqual(r.root.sent, []);
  assert.deepEqual(r.views[0].webContents!.sent, []);
});

// Keys go to the page that holds the keyboard, and the trace names how many
// events, never a key or a character.
test("an agent's keys go to the page holding the keyboard, and the trace names no character", async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/9', SLACK, BOUNDS);
  const keys = [...'swordfish'].map((ch) => ({ key: ch, modifiers: [], typed: ch }));
  assert.match(r.reg.agentKeys({ paneId: 'p1', keys }), /does not hold the keyboard/);
  r.reg.setKeyboard('p1');
  assert.equal(r.reg.agentKeys({ paneId: 'p1', keys }), '');
  const wc = r.views[0].webContents!;
  assert.equal(wc.sent.filter((e) => e.type === 'char').map((e) => (e as unknown as { keyCode: string }).keyCode).join(''), 'swordfish');
  assert.deepEqual(r.presses, [], 'a key is not a press');
  assert.deepEqual(kinds(r, 'agent-input').map((ev) => [ev.msg, ev.kv?.events]), [['keys', '27']]);
  assert.ok(!JSON.stringify(r.records).includes('swordfish'), 'a record spells what the agent typed');
});

// A view another screen needs is watched by its frame subscription: the frame
// its start presents is no change, the next is told once, and nothing more
// until fresh() takes it and watches again; an idle page tells nothing, and a
// view no longer needed is not watched.
test('a needed view tells its first change once, and fresh() watches it again', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://a.example/', BOUNDS);
  const wc = r.views[0].webContents!;
  wc.present();
  assert.equal(wc.subscriber, null, 'watched before it was needed');
  r.reg.setNeeded(['p1']);
  wc.present(); // the subscription's own first frame
  assert.deepEqual(r.changed, []);
  wc.present();
  wc.present();
  assert.deepEqual(r.changed, [{ paneId: 'p1', tileId: 'u1/7' }]);
  assert.equal(wc.subscriber, null, 'still copying frames after the change');
  r.reg.setNeeded(['p1']);
  assert.equal(wc.subscriber, null, 'a change not yet taken was watched again');

  wc.frame = Buffer.from('page');
  const got = await r.reg.fresh('p1');
  assert.equal(got.jpegBase64, Buffer.from('page').toString('base64'));
  assert.equal(wc.subscriptions, 2);
  wc.present();
  assert.equal(r.changed.length, 1, 'the refresh frame after fresh() read as a change');

  r.reg.setNeeded([]);
  assert.equal(wc.subscriber, null, 'watched once no longer needed');
});

// fresh() reuses the mirror's frame taken since the change, and captures
// otherwise.
test("fresh() takes the mirror's frame when it is newer than the change", async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://a.example/', BOUNDS);
  const wc = r.views[0].webContents!;
  r.reg.setNeeded(['p1']);
  wc.present();
  wc.present();
  wc.frame = Buffer.from('mirror');
  await r.reg.mirror('p1');
  wc.frame = Buffer.from('capture');
  assert.equal((await r.reg.fresh('p1')).jpegBase64, Buffer.from('mirror').toString('base64'));
  wc.present();
  wc.present(); // a change after the mirror's frame
  assert.equal((await r.reg.fresh('p1')).jpegBase64, Buffer.from('capture').toString('base64'));
});

// A quit takes no capture for another screen, as a remove takes none.
test('fresh() during a quit captures nothing', async () => {
  const r = rig();
  await r.reg.place('p1', 'u1/7', 'https://a.example/', BOUNDS);
  const wc = r.views[0].webContents!;
  let captures = 0;
  wc.capturePage = () => {
    captures++;
    return Promise.resolve({ isEmpty: () => false, toJPEG: () => Buffer.from('page') });
  };
  r.quit.now = true;
  assert.equal((await r.reg.fresh('p1')).jpegBase64, '');
  assert.equal(captures, 0);
});
