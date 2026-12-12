import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  pointerReport,
  SESSION_PARTITION,
  roundBounds,
  boundsEqual,
  parkedBounds,
  zoomChordKey,
  minWidthZoomFactor,
  composeZoom,
  allowPermission,
  webUrl,
  rootNavAllowed,
  ipcRefusal,
  serializeHistory,
  parseHistory,
  reviveNavigation,
  restoreRefused,
  restoreRefusedMessage,
  URL_MIN_LAYOUT_WIDTH,
  PARK_COORD,
  classifyRightPress,
  RIGHT_DRAG_THRESHOLD,
  RIGHT_DRAG_TIME_MS,
  toContentPoint,
  screenPointOf,
  framePress,
  sanitizeUserAgent,
  shouldSurfaceFailLoad,
  failLoadMessage,
  renderProcessGoneMessage,
  rendererLogLine,
} from './viewutil';

test('SESSION_PARTITION is persistent and shared by all tiles', () => {
  // The `persist:` prefix keeps it on disk, so logins and storage survive a
  // restart.
  assert.ok(SESSION_PARTITION.startsWith('persist:'));
  // One partition for every tile, so tiles share cookies and storage like tabs. There
  // is no per-tile keying.
});

test('roundBounds snaps to ints and floors size at 1', () => {
  assert.deepEqual(roundBounds({ x: 10.4, y: 20.6, width: 100.2, height: 50.9 }), {
    x: 10,
    y: 21,
    width: 100,
    height: 51,
  });
  assert.deepEqual(roundBounds({ x: 0, y: 0, width: 0, height: 0 }), {
    x: 0,
    y: 0,
    width: 1,
    height: 1,
  });
});

test('boundsEqual compares all four fields', () => {
  const a = { x: 1, y: 2, width: 3, height: 4 };
  assert.ok(boundsEqual(a, { ...a }));
  assert.ok(!boundsEqual(a, { ...a, x: 9 }));
  assert.ok(!boundsEqual(a, { ...a, height: 9 }));
});

test('sanitizeUserAgent drops the Electron and app tokens, keeps Chrome', () => {
  const ua =
    'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) ' +
    'Gridwell/0.1.0 Chrome/120.0.0.0 Electron/28.0.0 Safari/537.36';
  const out = sanitizeUserAgent(ua, 'Gridwell');
  // The two embedding tokens that trip browser-version gates are gone…
  assert.ok(!/Electron\//.test(out));
  assert.ok(!/Gridwell\//.test(out));
  // …but the genuine engine tokens and platform group survive intact.
  assert.ok(out.includes('Chrome/120.0.0.0'));
  assert.ok(out.includes('Safari/537.36'));
  assert.ok(out.includes('(X11; Linux x86_64)'));
  assert.ok(out.includes('(KHTML, like Gecko)'));
  // No double spaces left where tokens were removed.
  assert.ok(!/ {2}/.test(out));
});

test('sanitizeUserAgent is idempotent and tolerates a missing app name', () => {
  const clean =
    'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) ' +
    'Chrome/120.0.0.0 Safari/537.36';
  // Already clean, so unchanged, which also covers re-running on the output.
  assert.equal(sanitizeUserAgent(clean, 'Gridwell'), clean);
  // An empty app name still strips Electron without throwing on the regex.
  assert.ok(!/Electron\//.test(sanitizeUserAgent(`${clean} Electron/28.0.0`, '')));
});



test('parkedBounds moves a view far off-screen but keeps its size', () => {
  const p = parkedBounds(200, 100);
  assert.equal(p.x, PARK_COORD);
  assert.equal(p.y, PARK_COORD);
  assert.ok(p.x < -1000 && p.y < -1000); // genuinely off any display
  assert.equal(p.width, 200); // size preserved → un-parking is a pure move
  assert.equal(p.height, 100);
});

test('minWidthZoomFactor scales a narrow view to fit and clamps the floor', () => {
  const min = 640;
  assert.equal(minWidthZoomFactor(640, min), 1); // at the threshold → no scaling
  assert.equal(minWidthZoomFactor(800, min), 1); // wider → no scaling
  assert.equal(minWidthZoomFactor(320, min), 0.5); // half width → half zoom
  // Below the floor the zoom clamps at 0.25 rather than shrinking to nothing.
  assert.equal(minWidthZoomFactor(64, min), 0.25);
  assert.equal(minWidthZoomFactor(1, min), 0.25);
});

test('composeZoom multiplies layout and user zoom, clamped to the Chromium floor', () => {
  assert.equal(composeZoom(1, 1.5), 1.5); // wide pane, user zoomed in
  assert.equal(composeZoom(0.5, 2), 1); // they multiply
  assert.equal(composeZoom(1, 0), 1); // 0 = unset → 1.0
  assert.equal(composeZoom(0.25, 0.5), 0.25); // floor
});

test('URL_MIN_LAYOUT_WIDTH pins the production zoom-to-fit threshold', () => {
  // Below 800 the page keeps an 800px desktop layout scaled to fit, instead of
  // reflowing to a cramped semi-mobile layout.
  assert.equal(URL_MIN_LAYOUT_WIDTH, 800);
  assert.equal(minWidthZoomFactor(900, URL_MIN_LAYOUT_WIDTH), 1);
  assert.equal(minWidthZoomFactor(400, URL_MIN_LAYOUT_WIDTH), 0.5);
});

// A fast trackpad tap that drifts a few pixels past the 4px threshold is still
// a click, so the context menu fires. A fast flick past the far threshold is a
// gesture regardless of duration, and a hold-and-drag exceeding both small
// thresholds is a gesture too.
test('classifyRightPress requires both distance and time to classify as drag', () => {
  const dist = RIGHT_DRAG_THRESHOLD;
  const time = RIGHT_DRAG_TIME_MS;

  // Neither condition met: a click.
  assert.ok(!classifyRightPress(0, 0, 0, dist, time), 'zero movement, zero time → click');

  // Distance exceeded but the button released fast, which is trackpad jitter,
  // so a click.
  assert.ok(
    !classifyRightPress(dist + 1, 0, time - 1, dist, time),
    'distance exceeded but duration < threshold → click (jitter case)',
  );
  assert.ok(
    !classifyRightPress(0, dist + 1, time - 1, dist, time),
    'y-only distance exceeded, short hold → click',
  );

  // Time exceeded but barely any movement, so a click. The user just held.
  assert.ok(
    !classifyRightPress(0, 0, time + 100, dist, time),
    'long hold but no movement → click',
  );

  // Both conditions met, so a drag, the intentional pane gesture.
  assert.ok(
    classifyRightPress(dist + 1, 0, time, dist, time),
    'distance and time both at/above threshold → drag',
  );
  assert.ok(
    classifyRightPress(0, dist + 1, time + 100, dist, time),
    'y distance and time both exceeded → drag',
  );
  assert.ok(
    classifyRightPress(4, 4, time + 50, dist, time),
    'diagonal 5.66px movement with sufficient hold → drag',
  );

  // Exactly at the threshold distance. The comparison is strictly greater, so
  // equal is not exceeded.
  assert.ok(
    !classifyRightPress(dist, 0, time + 100, dist, time),
    'exactly at distance threshold, sufficient time → click (strict >)',
  );
});

// Unhandled, did-fail-load leaves a live url view blank with no signal. The
// filter ignores the two cases Chromium fires constantly, a cancelled or
// superseded navigation and any subframe failure, and surfaces a main-frame
// failure.
test('shouldSurfaceFailLoad ignores aborted navigations and subframe failures', () => {
  // ERR_ABORTED (-3) on the main frame. The page or user cancelled it, so it is
  // not a failure.
  assert.ok(!shouldSurfaceFailLoad(-3, true));
  // A real error code on a subframe, such as an ad iframe or tracking pixel.
  assert.ok(!shouldSurfaceFailLoad(-105, false));
  // ERR_ABORTED on a subframe. Either condition alone disqualifies.
  assert.ok(!shouldSurfaceFailLoad(-3, false));
  // A genuine main-frame failure, such as ERR_CONNECTION_REFUSED (-102) or the
  // unreachable port the e2e drives, must surface.
  assert.ok(shouldSurfaceFailLoad(-102, true));
  assert.ok(shouldSurfaceFailLoad(-105, true));
});

test('failLoadMessage includes the failed URL and prefers the description over the raw code', () => {
  const withDesc = failLoadMessage('http://127.0.0.1:9/', 'ERR_CONNECTION_REFUSED', -102);
  assert.ok(withDesc.includes('http://127.0.0.1:9/'));
  assert.ok(withDesc.includes('ERR_CONNECTION_REFUSED'));
  // Falls back to the numeric code when Chromium gives no description.
  const noDesc = failLoadMessage('http://x/', '', -102);
  assert.ok(noDesc.includes('-102'));
  assert.ok(noDesc.includes('http://x/'));
});

test('renderProcessGoneMessage includes the url when known, omits it cleanly when not', () => {
  assert.equal(
    renderProcessGoneMessage('https://example.com/', 'crashed'),
    'page crashed (crashed): https://example.com/',
  );
  // getURL() after a crash can come back empty, and the message must not end in
  // a dangling "page crashed: " with nothing after it.
  const noURL = renderProcessGoneMessage('', 'crashed');
  assert.equal(noURL, 'page crashed (crashed)');
  assert.ok(!noURL.endsWith(': '));
});

// The renderer's console, where the wasm client logs every surfaced notice, is
// invisible in the app's own stdout and stderr unless forwarded. The filter
// forwards warnings (level 2) and errors (level 3) with a [renderer:<level>]
// prefix, and keeps info and verbose chatter out.
test('rendererLogLine forwards warnings and errors only, with a level prefix', () => {
  assert.equal(rendererLogLine(0, 'verbose chatter'), null);
  assert.equal(rendererLogLine(1, 'info chatter'), null);
  assert.equal(rendererLogLine(2, 'gridwell: [conflict:UpdateText] reloaded'), '[renderer:warning] gridwell: [conflict:UpdateText] reloaded');
  assert.equal(rendererLogLine(3, 'gridwell: [rpc:MoveTile] MoveTile failed: x'), '[renderer:error] gridwell: [rpc:MoveTile] MoveTile failed: x');
});

test('serializeHistory strips pageState, caps around the active index, rebases', () => {
  const mk = (n: number) => ({ url: `https://x/${n}`, title: `t${n}`, pageState: 'BIG' });
  // A single entry is not worth persisting; a plain loadURL restores it.
  assert.equal(serializeHistory([mk(1)], 0), '');
  // Two entries round-trip, pageState gone.
  const two = JSON.parse(serializeHistory([mk(1), mk(2)], 1));
  assert.deepEqual(two, { index: 1, entries: [{ url: 'https://x/1', title: 't1' }, { url: 'https://x/2', title: 't2' }] });
  // 60 entries, active at the end, cap 50, so the last 50 are kept and the
  // index is rebased.
  const many = Array.from({ length: 60 }, (_, i) => mk(i));
  const capped = JSON.parse(serializeHistory(many, 59, 50));
  assert.equal(capped.entries.length, 50);
  assert.equal(capped.index, 49);
  assert.equal(capped.entries[0].url, 'https://x/10');
});

test('parseHistory validates and clamps; garbage falls back to null', () => {
  const good = parseHistory('{"index":1,"entries":[{"url":"https://a","title":"A"},{"url":"https://b","title":"B"}]}');
  assert.ok(good);
  assert.equal(good!.index, 1);
  assert.equal(parseHistory(undefined), null);
  assert.equal(parseHistory(''), null);
  assert.equal(parseHistory('not json'), null);
  assert.equal(parseHistory('{"index":0,"entries":[]}'), null);
  assert.equal(parseHistory('{"index":0,"entries":[{"url":""}]}'), null);
  // An out-of-range index clamps rather than breaking restore.
  const clamped = parseHistory('{"index":99,"entries":[{"url":"https://a","title":""}]}');
  assert.equal(clamped!.index, 0);
});

test('classifyRightPress: a fast flick past the far threshold is a drag (#119)', () => {
  const dist = 4;
  const time = 200;
  // 30px in 50ms is a drag even though the time gate fails.
  assert.equal(classifyRightPress(0, -30, 50, dist, time), true);
  // 10px in 50ms is past 4px but inside the far threshold and too fast, so a
  // click.
  assert.equal(classifyRightPress(10, 0, 50, dist, time), false);
  // Exactly at the far boundary stays a click, because the comparison is
  // strictly greater.
  assert.equal(classifyRightPress(24, 0, 50, dist, time), false);
});


// The modifier gate around the chord: no Ctrl/Cmd, no zoom. The key set
// itself is client/contentzoom's, pinned by gesture-threshold.test.ts.
test('zoomChordKey matches the wasm chord set', () => {
  assert.equal(zoomChordKey({ key: '=', control: true }), '=');
  assert.equal(zoomChordKey({ key: '+', control: true }), '+');
  assert.equal(zoomChordKey({ key: '-', meta: true }), '-');
  assert.equal(zoomChordKey({ key: '0', control: true }), '0');
  assert.equal(zoomChordKey({ key: '=', control: false, meta: false }), '');
  assert.equal(zoomChordKey({ key: 'a', control: true }), '');
  assert.equal(zoomChordKey({ key: 'F11', control: true }), '');
});

// 'openExternal' is the one permission that hands a navigation to the OS, where
// xdg-open sends an unhandled protocol to the default browser. Everything else
// keeps Electron's default grant.
test('allowPermission denies exactly openExternal', () => {
  assert.equal(allowPermission('openExternal'), false);
  assert.equal(allowPermission('notifications'), true);
  assert.equal(allowPermission('clipboard-read'), true);
  assert.equal(allowPermission('media'), true);
});

// Only web urls open below. Forwarding a non-web protocol would re-enter the
// external-protocol path, so it opens nowhere.
test('webUrl forwards web urls and drops everything else', () => {
  assert.equal(webUrl('https://example.com/x'), 'https://example.com/x');
  assert.equal(webUrl('HTTP://example.com'), 'HTTP://example.com');
  assert.equal(webUrl('zoommtg://zoom.us/join?confno=1'), null);
  assert.equal(webUrl('mailto:a@b.c'), null);
  assert.equal(webUrl('about:blank'), null);
  assert.equal(webUrl(''), null);
});

// The revive tie-break. url_string is user-editable through WriteContent
// while url_history is written only by the freeze, so they can disagree.
// Restoring the stack would navigate to the page the user just typed over, so
// the address wins.
test('reviveNavigation: the edited address beats a stale back-stack', () => {
  const history = JSON.stringify({
    index: 1,
    entries: [
      { url: 'https://a.example/', title: 'a' },
      { url: 'https://b.example/', title: 'b' },
    ],
  });
  // They agree, so the stack restores.
  assert.deepEqual(reviveNavigation('https://b.example/', history), {
    kind: 'restore',
    history: { index: 1, entries: [
      { url: 'https://a.example/', title: 'a' },
      { url: 'https://b.example/', title: 'b' },
    ] },
  });
  // The user edited the address, so it is plain-loaded and the stale stack is
  // dropped.
  assert.deepEqual(reviveNavigation('https://c.example/', history), { kind: 'load' });
  // Absent or invalid history gives a plain load, because a corrupt blob must
  // never break revive.
  assert.deepEqual(reviveNavigation('https://c.example/', ''), { kind: 'load' });
  assert.deepEqual(reviveNavigation('https://c.example/', '{broken'), { kind: 'load' });
});

test('restoreRefusedMessage names the pane, the reason and the consequence', () => {
  const m = restoreRefusedMessage('p3', new Error("ERR_FAILED (-2) loading 'gopher://x/'"));
  assert.ok(m.includes('p3'));
  assert.ok(m.includes('ERR_FAILED'));
  assert.ok(m.includes('gopher://x/'));
  assert.ok(m.includes('did not load'));
  // A rejection need not be an Error, and a reasonless one still reads.
  assert.ok(restoreRefusedMessage('p3', 'refused').includes('refused'));
  assert.ok(restoreRefusedMessage('p3', new Error('')).includes('no reason given'));
});

test('restoreRefused: only a live view whose stack Chromium turned down is a refusal', () => {
  const failed = new Error("ERR_FAILED (-2) loading 'https://app.slack.com/client'");
  const aborted = new Error("ERR_ABORTED (-3) loading 'https://app.slack.com/client'");
  const cases: [string, boolean, unknown, boolean][] = [
    ['a live view refused the stack', true, failed, true],
    ['a reason with no code, on a live view', true, 'refused', true],
    ['the view was closed or superseded under the restore', false, failed, false],
    ['closed under it, whatever the code', false, aborted, false],
    ['a newer navigation on the same view aborted it', true, aborted, false],
  ];
  for (const [name, live, err, want] of cases) {
    assert.equal(restoreRefused(live, err), want, name);
  }
});

test('toContentPoint subtracts the window chrome, not the view or the zoom', () => {
  // A window whose content starts 40px down and 10px in from the screen origin.
  const win = { getContentBounds: () => ({ x: 10, y: 40 }) };
  assert.deepEqual(toContentPoint(win, { sx: 10, sy: 40 }), { x: 0, y: 0 });
  assert.deepEqual(toContentPoint(win, { sx: 110, sy: 140 }), { x: 100, y: 100 });
  // A press above or left of the content area stays negative rather than
  // clamping: the canvas decides what an out-of-bounds press means.
  assert.deepEqual(toContentPoint(win, { sx: 0, sy: 0 }), { x: -10, y: -40 });
});

const CLIENT = 'http://127.0.0.1:43215';

test('rootNavAllowed: the main frame goes only to the client origin', () => {
  assert.equal(rootNavAllowed(CLIENT + '/', true, CLIENT), true);
  assert.equal(rootNavAllowed(CLIENT + '/?e2e=1#x', true, CLIENT), true);
  assert.equal(rootNavAllowed('http://[::1]:8080/', true, 'http://[::1]:8080'), true);
  assert.equal(rootNavAllowed('http://127.0.0.1:43216/', true, CLIENT), false, 'another port');
  assert.equal(rootNavAllowed('https://127.0.0.1:43215/', true, CLIENT), false, 'another scheme');
  assert.equal(rootNavAllowed('http://localhost:43215/', true, CLIENT), false, 'another host');
  assert.equal(rootNavAllowed('https://example.com/', true, CLIENT), false);
  assert.equal(rootNavAllowed('file:///home/joe/.gridwell/web-password', true, CLIENT), false);
  assert.equal(rootNavAllowed('data:text/html,x', true, CLIENT), false);
  assert.equal(rootNavAllowed('about:blank', true, CLIENT), false);
  assert.equal(rootNavAllowed('not a url', true, CLIENT), false);
  assert.equal(rootNavAllowed('data:text/html,x', true, 'null'), false, "an opaque origin is no client's");
});

test('rootNavAllowed: the main frame stays on the client, a subframe goes where it likes', () => {
  const cells: [string, boolean, boolean][] = [
    [CLIENT + '/', true, true],
    ['https://example.com/', true, false],
    ['file:///tmp/dropped.txt', true, false],
    ['https://example.com/', false, true],
  ];
  for (const [url, main, want] of cells) assert.equal(rootNavAllowed(url, main, CLIENT), want, `${url} main=${main}`);
});

test('ipcRefusal: the canvas verbs answer the root at the client, the view verbs a live view', () => {
  const root = { rootMainFrame: true, url: CLIENT + '/?e2e=1', liveView: false };
  const cells: [string, 'root' | 'view', typeof root, string | null][] = [
    ['the client', 'root', root, null],
    ['the root off the client', 'root', { ...root, url: 'https://example.com/' }, "the root window is not on the client's page"],
    ['a subframe of the client', 'root', { ...root, rootMainFrame: false }, "the sender is not the root window's main frame"],
    ['a live view on a canvas verb', 'root', { rootMainFrame: false, url: CLIENT + '/', liveView: true }, "the sender is not the root window's main frame"],
    ['a live view', 'view', { rootMainFrame: false, url: 'https://example.com/', liveView: true }, null],
    ['the root on a view verb', 'view', root, 'the sender is no live url view'],
  ];
  for (const [name, who, facts, want] of cells) assert.equal(ipcRefusal(who, facts, CLIENT), want, name);
});

test('screenPointOf takes a page\'s point only as two finite numbers', () => {
  assert.deepEqual(screenPointOf({ sx: 3, sy: -4 }), { sx: 3, sy: -4 });
  for (const bad of [undefined, null, {}, { sx: 1 }, { sx: '1', sy: 2 }, { sx: NaN, sy: 0 }, { sx: 0, sy: Infinity }]) {
    assert.equal(screenPointOf(bad), undefined, JSON.stringify(bad));
  }
});

test('framePress takes a press from a frame with its own widget, only as a press', () => {
  const win = { getContentBounds: () => ({ x: 100, y: 50 }) };
  const own = [9, 4];
  assert.deepEqual(framePress(win, 'p1', own, { button: 2, sx: 130, sy: 80 }), { paneId: 'p1', button: 2, x: 30, y: 30 });
  assert.deepEqual(framePress(win, 'p1', [4, 9, 4], { button: 0 }), { paneId: 'p1', button: 0 }, 'a touch carries no point');
  for (const main of [[], [4], [4, 4, 4]]) {
    assert.equal(framePress(win, 'p1', main, { button: 0, sx: 1, sy: 1 }), null, `input-event heard ${JSON.stringify(main)}`);
  }
  for (const bad of [undefined, null, {}, { button: 3, sx: 1, sy: 1 }, { button: '0', sx: 1, sy: 1 }, { button: 1 }, { button: 0, sx: 1 }, { button: 0, sx: NaN, sy: 0 }]) {
    assert.equal(framePress(win, 'p1', own, bad), null, JSON.stringify(bad));
  }
});

// Electron 44 sends no modifiers with a mouse event on Linux (measured). A
// move names the first of left, middle and right that is held; a press and a
// release speak of their own button alone. A button an event does not speak
// of counts as held, and an event that speaks of none carries no buttons:
// unknown is not up (client/gesture.RecoverReport).
test('pointerReport says what a view\'s mouse event holds, and no more', () => {
  const win = { getContentBounds: () => ({ x: 0, y: 0 }) };
  const held = (ie: { type: string; button?: string; modifiers?: string[] }) => pointerReport(win, ie)?.buttons;
  assert.equal(held({ type: 'mouseMove', button: 'none' }), 0);
  assert.equal(held({ type: 'mouseMove', button: 'right' }), 2, 'left and middle come first, so they are up');
  assert.equal(held({ type: 'mouseMove', button: 'middle' }), 6, 'right after middle is unknown');
  assert.equal(held({ type: 'mouseEnter', button: 'left' }), 7);
  assert.equal(held({ type: 'mouseDown', button: 'left' }), 7, 'a press says nothing of the other buttons');
  assert.equal(held({ type: 'mouseUp', button: 'right' }), 5, 'a release says only its own button is up');
  assert.equal(held({ type: 'mouseUp', button: 'right', modifiers: ['rightButtonDown', 'leftButtonDown'] }), 1);
  assert.equal(held({ type: 'mouseMove', button: 'left', modifiers: ['rightbuttondown'] }), 2, 'modifiers name every button');
  assert.equal(held({ type: 'mouseMove' }), undefined, 'a move naming no button says nothing');
  assert.equal(held({ type: 'mouseDown' }), undefined);
});

test('pointerReport is a move, an entry, a press or a release, never a leave or a wheel', () => {
  const win = { getContentBounds: () => ({ x: 100, y: 50 }) };
  assert.deepEqual(pointerReport(win, { type: 'mouseMove', button: 'right', globalX: 130, globalY: 80 }), { x: 30, y: 30, buttons: 2 });
  assert.deepEqual(pointerReport(win, { type: 'mouseUp', button: 'right', globalX: 130, globalY: 80 }), { x: 30, y: 30, buttons: 5 });
  assert.deepEqual(pointerReport(win, { type: 'mouseMove', globalX: 130, globalY: 80 }), { x: 30, y: 30 }, 'no buttons, not none');
  assert.equal(pointerReport(win, { type: 'mouseLeave', button: 'none', globalX: 130, globalY: 80 }), null, 'a view parked under a still pointer says it too');
  assert.equal(pointerReport(win, { type: 'mouseWheel', globalX: 130, globalY: 80 }), null);
  assert.equal(pointerReport(win, { type: 'touchStart' }), null);
});
