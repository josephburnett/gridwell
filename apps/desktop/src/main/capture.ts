import type { NativeImage, WebContents, WebContentsView } from 'electron';

// A frozen preview is zoomed up in larger panes, so it has to stay crisp.
const JPEG_QUALITY = 92;

// A parked or busy renderer can leave capturePage pending forever, and the
// freeze path detaches only after it resolves, so an unbounded wait strands the
// view over the pane just left.
export const CAPTURE_TIMEOUT_MS = 1500;

// One attempt's outcome, because a caller that sees only '' cannot tell a
// wedged renderer from a blank page. The kind is capturestreak's AttemptKind.
export type CaptureAttempt =
  | { kind: 'ok'; jpegBase64: string; ms: number }
  | { kind: 'empty' }
  | { kind: 'timeout'; timeoutMs: number }
  | { kind: 'rejected'; error: unknown }
  | { kind: 'view-gone'; error: unknown };

// What captureImage answers: the image itself where captureAttempt answers
// its JPEG.
type ImageAttempt = { kind: 'ok'; image: NativeImage; ms: number } | Exclude<CaptureAttempt, { kind: 'ok' }>;

// captureAttempt is captureImage as a JPEG, for a preview.
export async function captureAttempt(view: WebContentsView, timeoutMs = CAPTURE_TIMEOUT_MS): Promise<CaptureAttempt> {
  const shot = await captureImage(view, timeoutMs);
  if (shot.kind !== 'ok') return shot;
  const jpegBase64 = shot.image.toJPEG(JPEG_QUALITY).toString('base64');
  // A non-empty image that encodes to nothing is still no frame to show.
  return jpegBase64 ? { kind: 'ok', jpegBase64, ms: shot.ms } : { kind: 'empty' };
}

// captureImage is one capture of what a webContents shows now, a view's page
// or the root's. capturePage works on the visible attached view, so no
// offscreen mode is needed. Every way it can fail is a case here, because
// from outside they all look like a preview that froze.
export async function captureImage(view: { webContents: WebContents }, timeoutMs = CAPTURE_TIMEOUT_MS): Promise<ImageAttempt> {
  let pending: Promise<NativeImage>;
  const start = performance.now();
  try {
    // Reading webContents off a destroyed view throws synchronously.
    pending = view.webContents.capturePage();
  } catch (err) {
    return { kind: 'view-gone', error: err };
  }
  const settled = await settleWithin(pending, timeoutMs);
  if (settled.kind === 'timeout') return { kind: 'timeout', timeoutMs };
  if (settled.kind === 'rejected') return { kind: 'rejected', error: settled.error };
  const image = settled.value;
  if (!image || image.isEmpty()) return { kind: 'empty' };
  return { kind: 'ok', image, ms: performance.now() - start };
}

// A view's mirror frames: how many, their ms from the capture asked to the
// JPEG in hand, the longest, and their JPEG bytes. Its end record carries it.
export interface MirrorTally {
  frames: number;
  ms: number;
  maxMs: number;
  bytes: number;
}

export function noFrames(): MirrorTally {
  return { frames: 0, ms: 0, maxMs: 0, bytes: 0 };
}

export function tallyFrame(t: MirrorTally, ms: number, jpegBase64: string): void {
  t.frames++;
  t.ms += ms;
  t.maxMs = Math.max(t.maxMs, ms);
  t.bytes += Buffer.byteLength(jpegBase64, 'base64');
}

// What a mirror tick reads before it reads a frame. hidden is parked off the
// canvas; navigating is a main frame between its start and its load.
interface MirrorTarget {
  hidden: boolean;
  navigating: boolean;
}

// A pane with no surface to read is not an attempt at all. A parked view has
// none, and in a navigation the old document's is gone before the new one
// paints, where capturePage rejects: a page loading, not a frozen mirror, so
// capturestreak must not see it.
export function capturable(t: MirrorTarget): boolean {
  return !t.hidden && !t.navigating;
}

// For callers that only want the bytes: '' means no frame, whatever went wrong.
// The view-gone arm is rethrown so remove() reports "view crashed while
// closing".
export async function captureJpegBase64(view: WebContentsView, timeoutMs = CAPTURE_TIMEOUT_MS): Promise<string> {
  const attempt = await captureAttempt(view, timeoutMs);
  if (attempt.kind === 'view-gone') throw attempt.error;
  return attempt.kind === 'ok' ? attempt.jpegBase64 : '';
}

// The report the user reads. 'ok' is here so a new kind cannot be added with no
// description.
export function describeAttempt(attempt: CaptureAttempt | ImageAttempt): string {
  switch (attempt.kind) {
    case 'ok':
      return 'ok';
    case 'empty':
      return 'the renderer produced an empty frame';
    case 'timeout':
      return `capturePage did not answer within ${attempt.timeoutMs}ms`;
    case 'rejected':
      return `capturePage failed: ${String(attempt.error)}`;
    case 'view-gone':
      return `the view is gone: ${String(attempt.error)}`;
  }
}

// Settled keeps a timeout and a rejection distinguishable downstream.
type Settled<T> =
  | { kind: 'value'; value: T }
  | { kind: 'timeout' }
  | { kind: 'rejected'; error: unknown };

// settleWithin resolves, and never rejects, with what p did, or 'timeout'.
function settleWithin<T>(p: Promise<T>, ms: number): Promise<Settled<T>> {
  return new Promise<Settled<T>>((resolve) => {
    let done = false;
    const finish = (s: Settled<T>) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      resolve(s);
    };
    const timer = setTimeout(() => finish({ kind: 'timeout' }), ms);
    p.then(
      (value) => finish({ kind: 'value', value }),
      (error) => finish({ kind: 'rejected', error }),
    );
  });
}

// How often a mirrored view is captured. A copy of cadence.ShellMirrorMs, the
// owner: the two mirrors share one cadence, and Go and TypeScript share no
// source, so gesture-threshold.test.ts pins this to it.
export const MIRROR_INTERVAL_MS = 250;

type Timer = unknown;

interface PumpTimers {
  // Seams, so a test can read the scheduled cadence instead of waiting it out.
  setTimer?: (fn: () => void, ms: number) => Timer;
  clearTimer?: (timer: Timer) => void;
}

// MirrorPump captures the live panes whose preview another pane shows, on a timer,
// so those previews stay fresh. The renderer names them (pane.Mirrored), and the
// pump runs only while it names any. It owns the cadence: a caller that picked
// its own would be a second copy of a decision about how fresh a mirror is.
export class MirrorPump {
  private timer: Timer = null;
  private panes: readonly string[] = [];
  private readonly setTimer: (fn: () => void, ms: number) => Timer;
  private readonly clearTimer: (timer: Timer) => void;

  constructor(
    private readonly tick: (paneIds: readonly string[]) => Promise<void>,
    timers: PumpTimers = {},
  ) {
    this.setTimer = timers.setTimer ?? ((fn, ms) => setTimeout(fn, ms));
    this.clearTimer = timers.clearTimer ?? ((t) => clearTimeout(t as NodeJS.Timeout));
  }

  // setPanes replaces the set; the next round captures exactly it, and an
  // empty one stops the pump.
  setPanes(paneIds: readonly string[]): void {
    this.panes = [...paneIds];
    if (this.panes.length === 0) {
      this.stop();
    } else if (!this.timer) {
      this.schedule();
    }
  }

  stop(): void {
    if (this.timer) {
      this.clearTimer(this.timer);
      this.timer = null;
    }
  }

  private schedule(): void {
    const handle = this.setTimer(async () => {
      // One failed round must not end the pump: every mirrored preview would
      // stay frozen until the app restarts.
      await this.tick(this.panes).catch(() => {});
      // A stop, or a stop and a restart, while the round ran owns the timer.
      if (this.timer === handle) this.schedule();
    }, MIRROR_INTERVAL_MS);
    this.timer = handle;
  }
}
