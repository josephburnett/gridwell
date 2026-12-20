import { EV, type ForwardedRightdown, type ForwardStart, type PointerReport, type ScreenPoint } from './ipc';
import type { TraceEvent } from './trace';
import { toContentPoint } from './viewutil';
import { dragEnded, dragFollowed } from './viewtrace';

// A right-drag that became a pane gesture over a live url view, which the view
// keeps, re-aimed at the root page. Where the view stops telling, from its
// mouseLeave, main reads the cursor itself. On macOS AppKit gives the whole
// drag and its release to the view that took the press, and once the page
// parks it Chromium's RenderWidgetHostViewCocoa drops all of it, no leave
// included, so there main reads the cursor and the window server's buttons
// from the start (buttons.ts), and the right button up there is the release.

// One frame: how often main reads the cursor while the view cannot tell it.
export const CURSOR_POLL_MS = 16;

// How a follow ended; superseded is another view's drag beginning.
type FollowEnd = 'view-release' | 'window-release' | 'view-press' | 'page' | 'destroyed' | 'superseded';

// What one of the view's input events is to the follow: the channel to re-aim
// it on, whether the view can tell the pointer (clock stop) or no longer can
// (clock start), and whether the drag is over.
export function forwardedDragStep(type: string, button?: string): { to?: string; clock?: 'start' | 'stop'; end?: FollowEnd } {
  if (type === 'mouseMove') return { to: EV.rightMoveForward, clock: 'stop' };
  if (type === 'mouseLeave') return { clock: 'start' };
  if (type === 'mouseDown') return { end: 'view-press' };
  return type === 'mouseUp' && button === 'right' ? { to: EV.rightUpForward, end: 'view-release' } : {};
}

// MouseEvent.buttons bit of the right button, which a forwarded drag holds.
const RIGHT_HELD = 2;

// What one read of the cursor is to the follow, with the window server's
// buttons where main can ask (undefined otherwise): the drag's release when
// they say the right button is up, else a move. Unknown is not up.
export function polledStep(buttons?: number): { to: string; end?: FollowEnd } {
  if (buttons !== undefined && (buttons & RIGHT_HELD) === 0) return { to: EV.rightUpForward, end: 'window-release' };
  return { to: EV.rightMoveForward };
}

type Listener = (...args: any[]) => void;
type Timer = unknown;

// The view's webContents, as the follow uses it.
interface DragView {
  on(event: string, fn: Listener): unknown;
  removeListener(event: string, fn: Listener): unknown;
}

interface ForwardedDragDeps {
  win: { getContentBounds(): { x: number; y: number } };
  send: (channel: string, payload: unknown) => void;
  cursor: () => ScreenPoint;
  trace: (ev: TraceEvent) => void;
  setTimer?: (fn: () => void, ms: number) => Timer;
  clearTimer?: (timer: Timer) => void;
  // The window server's buttons, on a platform whose parked view tells main
  // nothing (platform.asksWindowServer); undefined is unknown.
  buttons?: () => Promise<number | undefined>;
}

// ForwardedDrag owns the one follow there is at a time.
export class ForwardedDrag {
  private seq = 0;
  private end: (how: FollowEnd) => void = () => {};
  private readonly setTimer: (fn: () => void, ms: number) => Timer;
  private readonly clearTimer: (timer: Timer) => void;

  constructor(private readonly d: ForwardedDragDeps) {
    this.setTimer = d.setTimer ?? ((fn, ms) => setTimeout(fn, ms));
    this.clearTimer = d.clearTimer ?? ((t) => clearTimeout(t as NodeJS.Timeout));
  }

  // start tells the page the view's right press became a drag, under an id
  // the page echoes to pageEnded when the gesture it armed is over, and where
  // the pointer is: heard, the view's last report, which the page's word
  // trails and so can already be the release, or with none, at, the move that
  // made it a drag. agent, for an agent's press, says whether the event being
  // heard is main's injection: the follow takes those alone, since a hand's
  // move is not the agent's drag, and never reads the cursor.
  start(view: DragView, paneId: string, at?: ScreenPoint, heard?: PointerReport, agent?: () => boolean): void {
    this.end('superseded');
    const id = ++this.seq;
    let timer: Timer = null;
    let last: ForwardedRightdown | undefined;
    let told = 0;
    let polled = 0;
    let live = true;
    const tell = (channel: string, p: ForwardedRightdown): void => {
      last = p;
      this.d.send(channel, p);
    };
    const stop = (): void => {
      if (timer) this.clearTimer(timer);
      timer = null;
    };
    const poll = (): void => {
      const tick = (buttons: number | undefined): void => {
        if (!live) return;
        const p = toContentPoint(this.d.win, this.d.cursor());
        const step = polledStep(buttons);
        if (step.end || p.x !== last?.x || p.y !== last?.y) {
          polled++;
          tell(step.to, p);
        }
        if (step.end) this.end(step.end);
        else poll();
      };
      timer = this.setTimer(() => {
        const asked = this.d.buttons?.();
        if (asked) void asked.then(tick);
        else tick(undefined);
      }, CURSOR_POLL_MS);
    };
    const blind = this.d.buttons !== undefined && !agent;
    const onInput = (_e: unknown, ie: { type: string; button?: string; globalX?: number; globalY?: number }): void => {
      const step = forwardedDragStep(ie.type, ie.button);
      if (agent && !agent()) {
        if (step.end === 'view-press') this.end(step.end);
        return;
      }
      if (agent && step.clock === 'start') return;
      if (step.clock === 'stop' && !blind) stop();
      if (step.to === EV.rightMoveForward) told++;
      if (step.to) tell(step.to, toContentPoint(this.d.win, { sx: ie.globalX ?? 0, sy: ie.globalY ?? 0 }));
      if (step.clock === 'start' && !timer) {
        this.d.trace(dragFollowed(paneId, true));
        poll();
      }
      if (step.end) this.end(step.end);
    };
    const onGone = (): void => this.end('destroyed');
    this.end = (how) => {
      this.end = () => {};
      live = false;
      stop();
      view.removeListener('input-event', onInput);
      view.removeListener('destroyed', onGone);
      this.d.trace(dragEnded(paneId, how, told, polled));
    };
    this.pageEnded = (ended) => {
      if (ended === id) this.end('page');
    };
    view.on('input-event', onInput);
    view.on('destroyed', onGone);
    this.d.trace(dragFollowed(paneId));
    const begun: ForwardStart = { id, ...heard };
    this.d.send(EV.rightForward, begun);
    if (heard) {
      told++;
      last = { x: heard.x, y: heard.y };
    } else if (at) {
      told++;
      tell(EV.rightMoveForward, toContentPoint(this.d.win, at));
    }
    if (blind) {
      this.d.trace(dragFollowed(paneId, true));
      poll();
    }
  }

  // pageEnded is the page's word that forward id's gesture is over, which
  // stops the follow wherever the release was learned.
  pageEnded: (id: number) => void = () => {};
}
