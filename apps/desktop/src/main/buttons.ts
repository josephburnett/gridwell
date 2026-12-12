import { spawn } from 'node:child_process';

// The window server's mouse button state on macOS, which main has no Electron
// API for: a live view that took a press tells main nothing of its drag once
// it is parked (forwardeddrag.ts), and only the window server knows the
// release came. osascript's JavaScript reads AppKit's
// NSEvent.pressedMouseButtons, one line in, one line out.
const JXA = `ObjC.import('AppKit');
const inp = $.NSFileHandle.fileHandleWithStandardInput;
const out = $.NSFileHandle.fileHandleWithStandardOutput;
while (inp.availableData.length > 0) {
  out.writeData($(String($.NSEvent.pressedMouseButtons) + '\\n').dataUsingEncoding($.NSUTF8StringEncoding));
}`;

// The half of a child process a reader uses, so buttons.test.ts drives a fake.
interface ButtonsProcess {
  stdin: { write(s: string): unknown; on(ev: 'error', fn: () => void): unknown };
  stdout: { on(ev: 'data', fn: (d: Buffer | string) => void): unknown };
  on(ev: 'exit' | 'error', fn: () => void): unknown;
  kill(): unknown;
}

// MouseButtons answers MouseEvent.buttons as the window server holds them, or
// undefined when it cannot ask: osascript would not start or died, and then
// it never asks again. undefined is unknown, never none held.
export class MouseButtons {
  private p: ButtonsProcess | null = null;
  private dead = false;
  private buf = '';
  private readonly waiting: ((b: number | undefined) => void)[] = [];

  constructor(private readonly start: () => ButtonsProcess = () => spawn('/usr/bin/osascript', ['-l', 'JavaScript', '-e', JXA])) {}

  read(): Promise<number | undefined> {
    if (this.dead) return Promise.resolve(undefined);
    const p = this.p ?? this.open();
    return new Promise((done) => {
      this.waiting.push(done);
      p.stdin.write('\n');
    });
  }

  close(): void {
    this.p?.kill();
  }

  private open(): ButtonsProcess {
    const p = this.start();
    this.p = p;
    p.stdout.on('data', (d) => {
      this.buf += d;
      for (let i = this.buf.indexOf('\n'); i >= 0; i = this.buf.indexOf('\n')) {
        const n = Number(this.buf.slice(0, i));
        this.buf = this.buf.slice(i + 1);
        this.waiting.shift()?.(Number.isInteger(n) && n >= 0 ? n : undefined);
      }
    });
    const gone = (): void => {
      this.dead = true;
      this.p = null;
      for (const done of this.waiting.splice(0)) done(undefined);
    };
    p.on('exit', gone);
    p.on('error', gone);
    p.stdin.on('error', gone);
    return p;
  }
}
