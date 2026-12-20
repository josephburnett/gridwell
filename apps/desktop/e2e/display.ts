import * as os from 'node:os';
import { spawn, ChildProcess } from 'node:child_process';

// The X display each Playwright worker owns. Every spec ends on the keyboard
// invariant, which reads OS focus, and two windows on one display take it from
// each other, so on Linux a worker starts its own Xvfb and everything it
// launches draws there: its Electron apps, their clipboard and xpointer.py's
// pointer. macOS has one window server, so a run there is one worker on it.

// What a CI runner's xvfb-run gave every spec before, so a window sized to the
// display's work area (window.ts) is the size the specs were written at.
const SCREEN = '1280x1024x24';

// workers is the run's worker count: GRIDWELL_E2E_WORKERS, else one per core
// but one, since each test's app, node and display use about a core between
// them; one on macOS. The timing project's own limit is 1 (playwright.config.ts).
export function workers(): number {
  if (process.platform === 'darwin') return 1;
  const asked = Number(process.env.GRIDWELL_E2E_WORKERS);
  if (Number.isInteger(asked) && asked > 0) return asked;
  return Math.max(1, os.availableParallelism() - 1);
}

export interface Display {
  name: string;
  stop: () => Promise<void>;
}

// startDisplay starts an Xvfb on a display number it picks free itself
// (-displayfd), so two runs on one host never meet.
export function startDisplay(): Promise<Display> {
  const x: ChildProcess = spawn('Xvfb', ['-displayfd', '3', '-screen', '0', SCREEN, '-nolisten', 'tcp'], {
    stdio: ['ignore', 'ignore', 'pipe', 'pipe'],
  });
  let err = '';
  x.stderr!.on('data', (d) => (err += d));
  const stop = () =>
    new Promise<void>((resolve) => {
      if (x.exitCode !== null || x.signalCode !== null) return resolve();
      x.once('exit', () => resolve());
      x.kill('SIGTERM');
    });
  return new Promise((resolve, reject) => {
    let out = '';
    const fail = (why: string) => {
      void stop();
      reject(new Error(`Xvfb did not start (${why}); it must be on PATH:\n${err}`));
    };
    const timer = setTimeout(() => fail('no display in 10 s'), 10_000);
    x.once('error', (e) => {
      clearTimeout(timer);
      fail(String(e));
    });
    x.once('exit', (code) => {
      clearTimeout(timer);
      fail(`exited ${code}`);
    });
    (x.stdio[3] as NodeJS.ReadableStream).on('data', (d) => {
      out += d;
      const m = /^(\d+)\n/.exec(out);
      if (!m) return;
      clearTimeout(timer);
      x.removeAllListeners('exit');
      resolve({ name: `:${m[1]}`, stop });
    });
  });
}
