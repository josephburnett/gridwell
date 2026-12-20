import { test as base, _electron as electron, ElectronApplication, Page } from '@playwright/test';
import * as path from 'node:path';
import * as fs from 'node:fs';
import * as net from 'node:net';
import { spawn, spawnSync, ChildProcess } from 'node:child_process';
import { GridwellDriver } from './driver';
import { dumpNow } from './trace';
import { setOracleAuth } from './oracle';
import { makeHome, homeEnv, removeHome } from './homes';
import { serveBin, treeEnv } from './runtree';
import { parseServingLine } from '../src/main/lines';
import { freePort } from '../src/main/freeport';
import { startDisplay } from './display';

// apps/desktop, the app directory `electron .` launches. The artifacts a launch
// runs come from the run's own snapshot, never from the checkout beside it
// (runtree.ts).
const DESKTOP_DIR = path.resolve(__dirname, '..');

// One directory to declare under server.yaml's `files:`. Its swatch in the +
// menu is "<label> (files)" (door.GridName).
export interface FilesRoot {
  root: string;
  label: string;
}

// A throwaway node directory: a server.yaml declaring the given files roots,
// whose first serve mints the ids and creates the store, as a real user's
// first run does. `extraYaml` appends raw sections such as a connections:
// list. Callers remove the returned dir on teardown.
export function seedHome(roots: FilesRoot[] = [], extraYaml = ''): string {
  const home = makeHome();
  fs.writeFileSync(path.join(home, 'server.yaml'), filesYaml(roots) + extraYaml);
  return home;
}

// server.yaml's files: section declaring roots, '' for none.
function filesYaml(roots: FilesRoot[]): string {
  let yaml = '';
  if (roots.length) {
    yaml += 'files:\n';
    for (const r of roots) yaml += `    - root: ${JSON.stringify(r.root)}\n      label: ${JSON.stringify(r.label)}\n`;
  }
  return yaml;
}

// A second `gridwell serve` a spec reaches through a direct connection. A node
// has exactly one home, so another writable space is another node.
export interface FarNode {
  label: string;
  home: string;
  child: ChildProcess;
}

// Boots a fresh node on a loopback port and waits for its banner. Its
// connection socket lives under its home, which the local node dials.
async function spawnFarNode(label: string, roots: FilesRoot[]): Promise<FarNode> {
  const home = makeHome();
  fs.writeFileSync(path.join(home, 'server.yaml'), filesYaml(roots));
  const port = await freePort();
  const child = spawn(serveBin(), ['serve', '--bind', `127.0.0.1:${port}`], {
    env: { ...process.env, ...treeEnv(), ...homeEnv(home) },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let output = '';
  child.stdout!.on('data', (d) => (output += d));
  child.stderr!.on('data', (d) => (output += d));
  const deadline = Date.now() + 15_000;
  for (;;) {
    if (output.split('\n').some((l) => parseServingLine(l)?.auth)) return { label, home, child };
    if (child.exitCode !== null || Date.now() > deadline) {
      child.kill('SIGKILL');
      throw new Error(`far node ${label} did not announce:\n${output}`);
    }
    await new Promise((r) => setTimeout(r, 50));
  }
}

// A byte relay in front of a far node's connection socket that holds every
// chunk ms before passing it on, each way, as a slow tunnel does, and that a
// spec can cut and mend, as a tunnel drops and comes back. The node dials it
// as it dials any socket and the far node serves its own connection API
// behind it, so no API is served or dialed a way the node never does; it
// only stands where ssh's forward stands.
interface Relay {
  server: net.Server;
  // cut closes every hop through it and refuses each new one until mend.
  cut(): void;
  mend(): void;
}

function relay(listen: string, target: string, ms: number): Promise<Relay> {
  const ends = new Set<() => void>();
  let cut = false;
  const server = net.createServer((near) => {
    if (cut) {
      near.destroy();
      return;
    }
    const far = net.connect(target);
    const end = () => {
      ends.delete(end);
      near.destroy();
      far.destroy();
    };
    ends.add(end);
    for (const [from, to] of [[near, far], [far, near]] as const) {
      from.on('data', (b) => setTimeout(() => to.destroyed || to.write(b), ms));
      from.on('close', () => setTimeout(end, ms));
      from.on('error', end);
    }
  });
  const r: Relay = {
    server,
    cut: () => {
      cut = true;
      for (const end of [...ends]) end();
    },
    mend: () => {
      cut = false;
    },
  };
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(listen, () => resolve(r));
  });
}

// The relays of the test running, by far node label; see farLinks.
const relays = new Map<string, Relay>();

async function stopFarNode(n: FarNode): Promise<void> {
  if (n.child.exitCode === null) {
    await new Promise<void>((resolve) => {
      const hard = setTimeout(() => {
        n.child.kill('SIGKILL');
        resolve();
      }, 3_000);
      n.child.once('exit', () => {
        clearTimeout(hard);
        resolve();
      });
      n.child.kill('SIGTERM');
    });
  }
  removeHome(n.home);
}


// The web password serve minted into the node directory. The file exists only once a
// serve has started there.
export function homePassword(home: string): string {
  return fs.readFileSync(path.join(home, 'web-password'), 'utf8').trim();
}

// The auth cookie the login form issues, the same token the serve banner
// carries, so oracle RPCs and a plain browser page can authenticate.
export async function loginToken(origin: string, password: string): Promise<string> {
  const res = await fetch(origin + '/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams({ password }).toString(),
    redirect: 'manual',
  });
  const m = /gridwell_auth=([0-9a-f]{64})/.exec(res.headers.get('set-cookie') ?? '');
  if (!m) throw new Error(`login at ${origin} issued no cookie (${res.status})`);
  return m[1];
}

// Blames a leaked sidecar on the test that caused it, rather than on a later
// one hitting a stale port or database lock.
async function assertSidecarExited(pid: number | null, closing: CloseTimes): Promise<void> {
  if (pid == null) return;

  // before-quit SIGTERMs the sidecar; 3 s to exit cleanly.
  const deadline = Date.now() + 3_000;
  while (Date.now() < deadline) {
    try {
      process.kill(pid, 0); // throws ESRCH when the process is gone
    } catch (err: unknown) {
      if ((err as NodeJS.ErrnoException).code === 'ESRCH') return; // gone
      return; // EPERM: it exists but is not ours to signal; treat as fine
    }
    await new Promise((r) => setTimeout(r, 100));
  }

  throw new Error(
    `e2e teardown leak: sidecar (pid ${pid}) still running ${Date.now() - closing.began} ms after app.close(); ` +
      `${closing.said()}; a parent pid of 1 is a sidecar the app never stopped:\n` +
      spawnSync('ps', ['-o', 'pid,ppid,stat,etime,command', '-p', String(pid)], { encoding: 'utf8' }).stdout,
  );
}

// What the teardown knows of the app's quit: when the close began, when the
// app's process exited, and the last step the quit sequence logged
// (src/main/quit.ts), which names what a stuck quit waits on.
class CloseTimes {
  began = 0;
  exited: number | null = null;
  step = 'no quit step logged';

  constructor(proc: ChildProcess | null) {
    const hear = (d: Buffer) => {
      for (const m of String(d).matchAll(/\[quit\] [^\n]*/g)) this.step = m[0];
    };
    proc?.stdout?.on('data', hear);
    proc?.stderr?.on('data', hear);
    proc?.once('exit', () => (this.exited = Date.now()));
  }

  said(): string {
    const exit = this.exited == null ? 'the app had not exited' : `the app exited ${this.exited - this.began} ms after it`;
    return `${exit}; its last quit step: ${this.step}`;
  }
}

type Fixtures = {
  // The seeded temp node directory the app launches on; the gw fixture reads its minted
  // web-password to authenticate the oracle.
  home: string;
  electronApp: ElectronApplication;
  window: Page;
  gw: GridwellDriver;
  // Set with test.use({ filesRoots: [...] }): the roots seedHome declares,
  // present from the first launch.
  filesRoots: FilesRoot[];
  // Far nodes to boot and connect directly, one row each in the + menu: the
  // second writable space a cross-namespace spec needs.
  extraNodes: string[];
  // Set with test.use({ farFilesRoots: [...] }): the roots every far node
  // declares, so its files are a source this node reaches.
  farFilesRoots: FilesRoot[];
  // Set with test.use({ farDelayMs: n }) to put n ms each way on every far
  // node's hop (relay); 0 dials each far node's socket directly.
  farDelayMs: number;
  // Set with test.use({ farCut: true }) to put a relay in front of every far
  // node's socket that farLinks cuts and mends.
  farCut: boolean;
  farLinks: { cut(label: string): void; mend(label: string): void };
  extraYaml: string;
  // Set with test.use({ forceDeviceScaleFactor: 2 }) for a window at a Retina
  // display's pixel density; 0 keeps the display's own.
  forceDeviceScaleFactor: number;
  // Set with test.use({ fontconfig: path }) to launch on that fontconfig
  // file; '' keeps the host's.
  fontconfig: string;
  // The keyboard invariant every spec ends on; see keyboardHeld.
  keyboardInvariant: void;
  failureEvidence: void;
};

// KEYBOARD_OPT_OUTS are specs that end the app mid-gesture by design, by
// title, each with its reason. keyboardHeld skips them.
export const KEYBOARD_OPT_OUTS: Record<string, string> = {};

// keyboardHeld is where typing would go against where it should: the
// keyboard's owner derived from live state (gesture.Keyboard, through the
// hook), against the element the root page holds and the webContents that
// holds OS focus. It answers null when they agree, or when the window is not
// focused or a gesture is in flight, which the invariant does not judge.
export async function keyboardHeld(app: ElectronApplication, win: Page): Promise<string | null> {
  const k = await win.evaluate(() => (window as any).__gridwellTest?.keyboard?.() ?? null).catch(() => null);
  if (!k || !k.settled) return null;
  const os = await app.evaluate(({ BrowserWindow }, pane) => {
    const w = BrowserWindow.getAllWindows()[0];
    if (!w || !w.isFocused()) return null;
    const view = pane ? (globalThis as any).__gwRegistry?.webContentsFor(pane) : undefined;
    return { root: w.webContents.isFocused(), view: view ? view.isFocused() : null };
  }, k.owner === 'page' ? k.pane : '');
  if (!os) return null;
  if (!k.holds) return `the owner is ${k.owner} (pane ${k.pane}) but the page holds ${k.active}`;
  if (k.owner === 'page' && os.view !== true) return `the owner is pane ${k.pane}'s page but its view does not hold OS focus (root ${os.root})`;
  if (k.owner !== 'page' && !os.root) return `the owner is the root's ${k.owner} but the root does not hold OS focus`;
  return null;
}

// The fixture launches the same `electron .` entry `make launch` uses, so the
// whole stack runs: renderer, wasm, Connect-RPC, server, SQLite. Each test gets
// a fresh temp node directory, and GRIDWELL_E2E=1 turns on the renderer's read-only
// introspection hook. Electron's userData is set to ~/.gridwell/electron both by the
// --user-data-dir flag and by applyUserDataOverride, so no test instance shares
// ~/.config/gridwell-desktop with the live app or a concurrent instance.
// The worker's own X display (display.ts), in DISPLAY before anything the
// worker launches reads it. A spec that launches an app of its own extends
// this rather than Playwright's test.
export const displayTest = base.extend<{}, { display: string }>({
  display: [
    async ({}, use) => {
      if (process.platform === 'darwin') return use('');
      const d = await startDisplay();
      process.env.DISPLAY = d.name;
      await use(d.name);
      await d.stop();
    },
    { scope: 'worker', auto: true },
  ],
});

export const test = displayTest.extend<Fixtures>({
  filesRoots: [[], { option: true }],
  extraNodes: [[], { option: true }],
  farFilesRoots: [[], { option: true }],
  farDelayMs: [0, { option: true }],
  farCut: [false, { option: true }],
  farLinks: async ({ home }, use) => {
    void home;
    const of = (label: string) => {
      const r = relays.get(label);
      if (!r) throw new Error(`no relay in front of ${label}: test.use({ farCut: true })`);
      return r;
    };
    await use({ cut: (label) => of(label).cut(), mend: (label) => of(label).mend() });
  },
  extraYaml: ['', { option: true }],
  forceDeviceScaleFactor: [0, { option: true }],
  fontconfig: ['', { option: true }],

  // After every test that passed, the keyboard is where its owner says.
  keyboardInvariant: [
    async ({ electronApp, window }, use, testInfo) => {
      await use();
      if (testInfo.status !== testInfo.expectedStatus || KEYBOARD_OPT_OUTS[testInfo.title]) return;
      let miss: string | null = null;
      for (let i = 0; i < 20; i++) {
        miss = await keyboardHeld(electronApp, window);
        if (!miss) return;
        await new Promise((r) => setTimeout(r, 100));
      }
      throw new Error(`keyboard invariant: ${miss}`);
    },
    { auto: true },
  ],

  // After every test that failed, evidence.json in its output: what the page
  // and main hold, and the node's trace ring, since a CI runner's failure is
  // read from its artifacts alone.
  failureEvidence: [
    async ({ electronApp, window, home }, use, testInfo) => {
      await use();
      if (testInfo.status === testInfo.expectedStatus) return;
      const e: Record<string, unknown> = {};
      const take = async (k: string, f: () => Promise<unknown>) => {
        e[k] = await Promise.race([f(), new Promise((r) => setTimeout(() => r('timed out'), 10_000))]).catch(
          (err) => `failed: ${err}`,
        );
      };
      const hook = (fn: string) => () => window.evaluate((n) => (window as any).__gridwellTest[n](), fn);
      for (const fn of ['panes', 'idleDetail', 'errors', 'urlViews', 'keyboard', 'outbox']) await take(fn, hook(fn));
      await take('main', () =>
        electronApp.evaluate(({ webContents }) => webContents.getAllWebContents().map((w) => ({ id: w.id, url: w.getURL() }))),
      );
      await take('trace', async () => {
        const origin = new URL(window.url()).origin;
        return (await dumpNow(window, origin, await loginToken(origin, homePassword(home)))).lines;
      });
      fs.writeFileSync(testInfo.outputPath('evidence.json'), JSON.stringify(e, null, 1));
    },
    { auto: true, timeout: 40_000 },
  ],

  home: async ({ filesRoots, extraNodes, farFilesRoots, farDelayMs, farCut, extraYaml }, use) => {
    // Far nodes come up before the local node, so its boot-time connect learns
    // each landing synchronously. They go down after the app closes, because
    // this fixture's teardown runs after electronApp's.
    const far: FarNode[] = [];
    for (const label of extraNodes) far.push(await spawnFarNode(label, farFilesRoots));
    let yaml = extraYaml;
    if (far.length) {
      yaml += 'connections:\n';
      for (const n of far) {
        let addr = path.join(n.home, 'federation.sock');
        if (farDelayMs > 0 || farCut) {
          const relayed = path.join(n.home, 'relayed.sock');
          relays.set(n.label, await relay(relayed, addr, farDelayMs));
          addr = relayed;
        }
        yaml += `    - name: ${n.label}\n      label: ${n.label}\n      addr: ${addr}\n`;
      }
    }
    await use(seedHome(filesRoots, yaml));
    for (const r of relays.values()) r.server.close();
    relays.clear();
    for (const n of far) await stopFarNode(n);
  },

  electronApp: async ({ home, forceDeviceScaleFactor, fontconfig }, use, testInfo) => {
    // Created before launch, so the flag below is valid.
    const electronDir = path.join(home, 'electron');
    fs.mkdirSync(electronDir, { recursive: true });
    const app = await electron.launch({
      // A Chromium switch, so the isolated profile is picked up before the
      // Node.js main script runs; Playwright intercepts app.isReady(), so
      // index.ts's setPath would come too late. The flag must precede the app
      // path ('.'), because Electron treats everything after it as app args.
      args: [
        `--user-data-dir=${electronDir}`,
        ...(forceDeviceScaleFactor ? [`--force-device-scale-factor=${forceDeviceScaleFactor}`] : []),
        '.',
      ],
      cwd: DESKTOP_DIR,
      env: {
        ...process.env,
        GRIDWELL_E2E: '1',
        ...(fontconfig ? { FONTCONFIG_FILE: fontconfig } : {}),
        ...homeEnv(home),
        ...treeEnv(),
      },
    });
    const closing = new CloseTimes(app.process());
    await use(app);

    // ── Teardown (runs after every test, pass or fail) ──────────────────────

    // Teardown must complete from any spec end state, including a spec that
    // died with a live shell attached. If it hangs, the worker is SIGKILLed at
    // the test timeout, every cleanup below is skipped, and the report gains an
    // unattributed error that reads as a flake.

    // index.ts exposes the pid under GRIDWELL_E2E=1; null if boot never
    // finished.
    let sidecarPid: number | null = null;
    try {
      sidecarPid = await app.evaluate(
        () => (globalThis as { __gwSidecarPid?: number }).__gwSidecarPid ?? null,
      );
    } catch {
      // The app already crashed or closed; the pid is unknown.
    }

    // close() settles when the app's stdio closes, so a process the app
    // started that still holds them, as a tmux server once held every
    // descriptor Electron leaked to the node (cli.closeInheritedOnExec), keeps
    // it pending after the app exited. That is a leak, so it fails the test,
    // after the cleanup below has run. An app that has not exited by then is
    // killed and the test annotated quit-hang: an intermittent hang of the
    // quit itself, seen with a live url view, whose cause is not yet named. A
    // spec that ended by quitting the app leaves no process handle to read,
    // and teardown must still finish.
    let proc: ChildProcess | null = null;
    try {
      proc = app.process();
    } catch {
      // Already exited.
    }
    closing.began = Date.now();
    const closed = await Promise.race([
      app.close().then(
        () => true,
        () => true,
      ),
      new Promise<boolean>((r) => {
        const t = setTimeout(() => r(false), 10_000);
        t.unref?.();
      }),
    ]);
    const hung = !closed && proc != null && proc.exitCode === null;
    if (hung) {
      const description = `the app did not quit within 10s of electronApp.close(); killed; ${closing.said()}`;
      testInfo.annotations.push({ type: 'quit-hang', description });
      console.warn(`[e2e teardown] ${description}`);
      // The sidecar would otherwise never receive before-quit's SIGTERM.
      proc!.kill('SIGKILL');
      if (sidecarPid != null) {
        try {
          process.kill(sidecarPid, 'SIGKILL');
        } catch {
          // already gone
        }
      }
    }

    // After the sidecar is gone, so no shell reconnect can start a server the
    // kill would miss.
    await assertSidecarExited(sidecarPid, closing);

    removeHome(home);
    if (!closed && !hung) {
      throw new Error(
        'e2e teardown leak: the app exited but electronApp.close() did not settle in 10s: ' +
          'a process the app started still holds its stdio',
      );
    }
  },

  window: async ({ electronApp }, use) => {
    const win = await electronApp.firstWindow();
    // CI sets GRIDWELL_E2E_VERBOSE=1 to mirror the renderer console and the
    // main and sidecar stdio into the worker's stdout, because the trace
    // records gestures and never the console.
    if (process.env.GRIDWELL_E2E_VERBOSE === '1') {
      win.on('console', (msg) => console.log(`[renderer:${msg.type()}] ${msg.text()}`));
      win.on('pageerror', (err) => console.log(`[renderer:pageerror] ${err.message}`));
      const proc = electronApp.process();
      proc.stdout?.on('data', (d: Buffer) => process.stdout.write(`[main] ${d}`));
      proc.stderr?.on('data', (d: Buffer) => process.stdout.write(`[main:err] ${d}`));
    }
    // The sidecar reports ready, then the wasm boots and installs the hook.
    await win.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
    // Boot is not done at hook-install: the focused pane's anchor resolves
    // through Handshake and then HomeGrid, and a first focused() read can catch
    // anchor="" and compare against nothing. Ready means anchored.
    await win.waitForFunction(
      () => {
        const t = (window as any).__gridwellTest;
        try {
          return (t.panes() as Array<{ focused: boolean; anchor: string }>).some(
            (p) => p.focused && p.anchor !== '',
          );
        } catch {
          return false;
        }
      },
      null,
      { timeout: 30_000 },
    );
    await use(win);
  },

  gw: async ({ electronApp, window, home }, use) => {
    const origin = new URL(window.url()).origin;
    setOracleAuth(origin, await loginToken(origin, homePassword(home)));
    const gw = new GridwellDriver(window, origin);
    // GRIDWELL_E2E_WINDOW=WxH runs the suite at another runner's window,
    // which window.ts sizes to its display's work area (macos-latest's is
    // 1024 wide).
    const size = /^(\d+)x(\d+)$/.exec(process.env.GRIDWELL_E2E_WINDOW ?? '');
    if (size) await gw.resizeWindow(electronApp, Number(size[1]), Number(size[2]));
    await use(gw);
  },
});

// So specs import expect from './fixtures' without a second import.
export { expect } from './expect';
