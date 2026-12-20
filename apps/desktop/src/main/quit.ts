import { logLine } from './trace';

// The quit sequence. Quit is two-phase, because the renderer's unload flush
// needs the views and the sidecar still alive: close the windows, wait for
// each beforeunload, then stop the sidecar. Tearing either down first loses the
// live tile's page, trail and unsaved text.

// The cap on that wait. A renderer that never acknowledges its unload would
// otherwise strand the sidecar and the app with no window.
export const QUIT_FLUSH_WATCHDOG_MS = 2000;

type Timer = unknown;

interface QuitFlushDeps {
  // Resolves once every window has emitted 'closed'.
  closeWindows: () => Promise<void>;
  stopMirror: () => void;
  // Detaches the live views for their localStorage flush.
  removeAll: () => Promise<void>;
  stopSidecar: () => void;
  quit: () => void;
  // Posts what the ring holds, and is never awaited; see stopTrace.
  flushTrace: () => void;
  // Ends the trace's traffic. A request Chromium is still carrying when the
  // windows go keeps the app from exiting at all, so nothing may be in flight
  // past this point.
  stopTrace: () => void;
  // Seams, so a test can watch the watchdog instead of waiting it out.
  setTimer?: (fn: () => void, ms: number) => Timer;
  clearTimer?: (timer: Timer) => void;
}

// One quit. Whichever comes first, the windows or the watchdog, ends the wait
// and the teardown runs exactly once. Its steps go to main's console, which
// outlives the trace.
export class QuitFlush {
  // True once the sidecar has been told to stop.
  done = false;
  private started = false;
  private timer: Timer = null;

  constructor(private readonly deps: QuitFlushDeps) {}

  // beforeQuit answers whether to hold this quit, and the first starts the
  // teardown. Every quit is held until the sidecar is told, whoever raised it:
  // on Linux and Windows the windows' close raises one while views detach.
  beforeQuit(): boolean {
    if (this.done || this.started) return !this.done;
    this.started = true;
    logLine('log', '[quit] closing the windows');
    // While the windows are still up: the API dies with the sidecar, so this
    // is the last batch that can land.
    this.deps.flushTrace();
    const set = this.deps.setTimer ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
    this.timer = set(() => this.finish('the watchdog fired'), QUIT_FLUSH_WATCHDOG_MS);
    const closed = () => this.finish('the windows closed');
    void this.deps.closeWindows().then(closed, closed);
    return true;
  }

  private finish(why: string): void {
    if (this.timer === null) return;
    const clear = this.deps.clearTimer ?? ((t: Timer) => clearTimeout(t as NodeJS.Timeout));
    clear(this.timer);
    this.timer = null;
    logLine('log', `[quit] ${why}; detaching the views`);
    // The windows are gone, so no post may be in flight from here on.
    this.deps.stopTrace();
    this.deps.stopMirror();
    const done = (): void => {
      logLine('log', '[quit] stopping the sidecar');
      this.deps.stopSidecar();
      this.done = true;
      this.deps.quit();
    };
    // A view that will not detach must not hold the sidecar open.
    void this.deps.removeAll().then(done, done);
  }
}
