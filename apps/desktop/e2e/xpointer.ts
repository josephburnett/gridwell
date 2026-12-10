import * as path from 'node:path';
import { spawn, ChildProcessWithoutNullStreams } from 'node:child_process';
import type { ElectronApplication } from '@playwright/test';

// XPointer is the OS's own pointer, in canvas pixels: the X server's
// (xpointer.py), or on macOS the window server's (macpointer.py). It is the
// input a user's mouse makes, which reaches a live url view's native widget
// where Playwright's synthetic input reaches only the root page.
export class XPointer {
  private readonly p: ChildProcessWithoutNullStreams;
  private buf = '';
  private waiting: ((line: string) => void)[] = [];

  private constructor(private readonly origin: { x: number; y: number }) {
    const driver = process.platform === 'darwin' ? 'macpointer.py' : 'xpointer.py';
    this.p = spawn('python3', [path.join(__dirname, driver)], { stdio: 'pipe' });
    this.p.stdout.on('data', (d) => {
      this.buf += d;
      for (let i = this.buf.indexOf('\n'); i >= 0; i = this.buf.indexOf('\n')) {
        const line = this.buf.slice(0, i);
        this.buf = this.buf.slice(i + 1);
        this.waiting.shift()?.(line);
      }
    });
  }

  // open maps canvas pixels through the window's content bounds, as main does.
  static async open(app: ElectronApplication): Promise<XPointer> {
    const cb = await app.evaluate(({ BaseWindow }) => BaseWindow.getAllWindows()[0].getContentBounds());
    return new XPointer({ x: cb.x, y: cb.y });
  }

  private ask(cmd: string): Promise<string> {
    return new Promise((res, rej) => {
      if (this.p.exitCode !== null) return rej(new Error(`xpointer exited ${this.p.exitCode}`));
      this.waiting.push(res);
      this.p.stdin.write(cmd + '\n');
    });
  }

  async move(x: number, y: number): Promise<void> {
    await this.ask(`move ${Math.round(this.origin.x + x)} ${Math.round(this.origin.y + y)}`);
  }

  // button: 1 left, 2 middle, 3 right.
  async down(button: number): Promise<void> {
    await this.ask(`down ${button}`);
  }

  async up(button: number): Promise<void> {
    await this.ask(`up ${button}`);
  }

  // wheel turns the wheel n notches at the pointer, down when positive.
  async wheel(n: number): Promise<void> {
    await this.ask(`wheel ${n}`);
  }

  // ctrl holds Control, or lets it go, as a trackpad pinch's wheel carries it.
  async ctrl(down: boolean): Promise<void> {
    await this.ask(`ctrl ${down ? 'down' : 'up'}`);
  }

  // pixel is the screen at canvas (x, y), what the user sees there.
  async pixel(x: number, y: number): Promise<number[]> {
    const s = await this.ask(`pixel ${Math.round(this.origin.x + x)} ${Math.round(this.origin.y + y)}`);
    if (s === 'unsupported') throw new Error('this pointer reads no pixel (macpointer.py)');
    return s.split(' ').map(Number);
  }

  close(): void {
    this.p.stdin.end();
  }
}
