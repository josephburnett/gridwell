import { BrowserWindow, Menu, screen } from 'electron';
import * as path from 'node:path';
import { rendererLogLine, rootNavAllowed } from './viewutil';
import { logLine, trace } from './trace';
import { rendererCrashed, rendererTail, reportCrash } from './crashlog';
import { windowFocused, windowGone, windowLoadFailed, windowNavRefused, windowResponsive, windowState, windowStateRecorder } from './viewtrace';
import { PLATFORM } from './platform';

// A read of a destroyed window throws uncaught, which hangs main behind an
// error dialog.
function traceState(win: BrowserWindow, cause: string): void {
  if (win.isDestroyed()) return;
  const bounds = win.getBounds();
  const display = screen.getDisplayMatching(bounds);
  const [minW, minH] = win.getMinimumSize();
  const [maxW, maxH] = win.getMaximumSize();
  trace(
    windowState(cause, {
      resizable: win.isResizable(),
      maximized: win.isMaximized(),
      fullScreen: win.isFullScreen(),
      minimizable: win.isMinimizable(),
      maximizable: win.isMaximizable(),
      bounds,
      workArea: display.workAreaSize,
      scaleFactor: display.scaleFactor,
      platform: PLATFORM,
      electron: process.versions.electron,
      minSize: [minW, minH],
      maxSize: [maxW, maxH],
    }),
  );
}

interface RootWindow {
  win: BrowserWindow;
}

// The top-level window that hosts the wasm canvas app. It is a BrowserWindow
// because its web contents auto-fill the window, so the canvas always matches
// its size; a manually-sized WebContentsView drifts under tiling and HiDPI
// window managers such as WSLg. Live url tiles are children of win.contentView.
export function createRootWindow(origin: string): RootWindow {
  // The default menu eats space and, on Linux, renders inside the window.
  Menu.setApplicationMenu(null);

  // The fallback if the window manager ignores the maximize below.
  const { width, height } = screen.getPrimaryDisplay().workAreaSize;

  const win = new BrowserWindow({
    width,
    height,
    backgroundColor: '#0c0d11',
    title: 'Gridwell',
    autoHideMenuBar: true,
    minimizable: true,
    maximizable: true,
    // macOS: a press on a window that is not key lands on what it hits,
    // a live url view included, instead of only activating the window.
    acceptFirstMouse: true,
    webPreferences: {
      preload: path.join(__dirname, '..', 'preload', 'preload.js'),
      contextIsolation: true,
      nodeIntegration: false,
      // sandbox:false lets the preload require its sibling ipc module; the
      // renderer is single-tenant, loopback-only and first-party.
      sandbox: false,
    },
  });

  win.maximize();
  const state = windowStateRecorder((cause) => traceState(win, cause));
  state.now('create');

  // ?e2e=1 makes the wasm client install its read-only window.__gridwellTest.
  const query = process.env.GRIDWELL_E2E === '1' ? '?e2e=1' : '';
  // A rejection needs no notice of ours: no renderer exists yet to draw one,
  // and Chromium paints its own error page in the window.
  void win.loadURL(origin + '/' + query);

  // See viewutil.rootNavAllowed.
  const stay = (e: { url: string; isMainFrame: boolean; preventDefault: () => void }) => {
    if (rootNavAllowed(e.url, e.isMainFrame, origin)) return;
    e.preventDefault();
    trace(windowNavRefused(e.url));
  };
  win.webContents.on('will-navigate', stay);
  win.webContents.on('will-redirect', stay);

  // Forwarded to main's console, trace and crash tail, which outlive a
  // renderer that panicked; see trace.lineEvent.
  win.webContents.on('console-message', (_e, level, message) => {
    const line = rendererLogLine(level, message);
    if (!line) return;
    logLine('error', line, 'renderer');
    rendererTail.push(line);
  });

  // The canvas's death takes the client's ring with it, so it writes the
  // crash file a dead node does.
  win.webContents.on('render-process-gone', (_e, details) => {
    trace(windowGone(details.reason, details.exitCode));
    if (rendererCrashed(details.reason)) reportCrash('renderer-gone', { reason: details.reason, exitCode: String(details.exitCode) });
  });
  win.on('unresponsive', () => trace(windowResponsive(false)));
  win.on('responsive', () => trace(windowResponsive(true)));
  win.webContents.on('did-fail-load', (_e, code, description, url, isMainFrame) => {
    if (isMainFrame) trace(windowLoadFailed(code, url, description));
  });

  win.on('focus', () => trace(windowFocused(true)));
  win.on('blur', () => trace(windowFocused(false)));
  for (const cause of ['maximize', 'unmaximize', 'enter-full-screen', 'leave-full-screen'] as const) {
    win.on(cause as 'maximize', () => state.now(cause));
  }
  win.on('resize', () => state.settle('resize'));
  win.on('move', () => state.settle('move'));
  win.on('closed', state.stop);

  // A fullscreen window can keep its old bounds when the display geometry
  // changes. Only while fullscreen: a normal window is the user's to size.
  screen.on('display-metrics-changed', () => {
    if (win.isDestroyed() || !win.isFullScreen()) return;
    const d = screen.getDisplayMatching(win.getBounds());
    win.setBounds(d.bounds);
  });

  // The removed application menu carried the F11 accelerator, so it is bound
  // here, with Ctrl/Cmd+M for a window manager that offers no decoration. Only
  // while the canvas has focus; webviews.ts mirrors F11 for a live view.
  win.webContents.on('before-input-event', (event, input) => {
    if (input.type !== 'keyDown') return;
    if (input.key === 'F11') {
      win.setFullScreen(!win.isFullScreen());
      event.preventDefault();
    } else if ((input.control || input.meta) && (input.key === 'm' || input.key === 'M')) {
      win.minimize();
      event.preventDefault();
    }
  });

  return { win };
}
