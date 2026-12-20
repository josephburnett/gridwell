import { test, expect, homePassword, loginToken } from './fixtures';
import { pickFromNativeMenu } from './choicemenu';
import { dumpNow, readDump } from './trace';
import { clientStats } from './tracebudget';

// A live surface refreshes the tile's shared preview only while another pane
// shows it, and once at a park, when its own pane draws the preview: pane.Mirrored
// decides the first. A lone live pane costs no capture at all, and a second
// pane showing the tile's grid tracks it.

// The canvas pixel at a screen point, as [r, g, b].
async function pixelAt(window: any, x: number, y: number): Promise<number[]> {
  return window.evaluate(
    ([px, py]: [number, number]) => {
      const c = document.getElementById('canvas') as HTMLCanvasElement;
      const dpr = c.width / c.getBoundingClientRect().width;
      const d = c.getContext('2d')!.getImageData(Math.round(px * dpr), Math.round(py * dpr), 1, 1).data;
      return [d[0], d[1], d[2]];
    },
    [x, y],
  );
}

test('a live url is captured only while another pane shows it @timing', async ({ electronApp, gw, window }) => {
  const mirrorCalls = () =>
    electronApp.evaluate(() => (globalThis as any).__gwRegistry.mirrorCalls as number);
  const liveIn = (paneId: string) =>
    electronApp.evaluate((_e, id) => (globalThis as any).__gwRegistry.has(id) as boolean, paneId);
  // Paints the live page one flat color, so the preview another pane draws of it
  // can be read back as a pixel.
  const paint = (paneId: string, color: string) =>
    electronApp.evaluate(
      (_e, [id, c]) =>
        (globalThis as any).__gwRegistry
          .webContentsFor(id)
          .executeJavaScript(
            `document.documentElement.style.background='${c}';document.body.style.background='${c}';document.body.innerHTML=''`,
          ),
      [paneId, color] as [string, string],
    );
  const c = await gw.cadences();

  await gw.enterSource('home');
  const home = await gw.focused();
  const cx = Math.round(home.cx);
  const cy = Math.round(home.cy);
  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', `${gw.origin}/wasm_exec.js?mirror=1`);
  await window.locator('#gw-url-form').evaluate((f: HTMLFormElement) => f.requestSubmit());
  await expect.poll(() => liveIn(home.id), { timeout: 15_000 }).toBe(true);
  await gw.waitIdle();

  // Alone: nothing else draws the tile, so nothing is captured.
  const alone = await mirrorCalls();
  await window.waitForTimeout(c.shellMirrorMs * 8);
  expect(await mirrorCalls(), 'a lone live pane was captured').toBe(alone);

  // Back out, then open the tile live in a new pane below. The original pane
  // stays on the grid, where the tile's preview is drawn.
  await gw.middleClickPane();
  await expect.poll(() => liveIn(home.id)).toBe(false);
  await gw.ctrlDescendCell(cx, cy);
  await expect.poll(async () => (await gw.panes()).length).toBe(2);
  const below = await gw.focused();
  expect(below.id).not.toBe(home.id);
  await expect.poll(() => liveIn(below.id), { timeout: 15_000 }).toBe(true);
  const shown = await mirrorCalls();
  await expect.poll(mirrorCalls, { message: 'the mirrored pane is being captured' }).toBeGreaterThan(shown + 2);

  // The preview in the grid pane follows the page.
  const cell = await gw.cellCenter(home.id, cx, cy);
  await paint(below.id, '#ff0000');
  await expect
    .poll(async () => {
      const [r, g, b] = await pixelAt(window, cell.x, cell.y);
      return r > 200 && g < 60 && b < 60;
    }, { message: 'the grid pane shows the page gone red', timeout: 10_000 })
    .toBe(true);
  await paint(below.id, '#0000ff');
  await expect
    .poll(async () => {
      const [r, g, b] = await pixelAt(window, cell.x, cell.y);
      return r < 60 && g < 60 && b > 200;
    }, { message: 'and then blue', timeout: 10_000 })
    .toBe(true);

  // What the mirror cost and what main holds with a live view, from the
  // records a Dump logs writes, reported.
  const paneOf = async (id: string) => (await gw.panes()).find((p) => p.id === id)!;
  await gw.focusPane(await paneOf(home.id));
  const popped = pickFromNativeMenu(electronApp, 'Dump logs');
  await gw.rightClickCircle();
  await popped;
  let file = '';
  await expect.poll(async () => {
    const n = (await window.evaluate(() => (window as any).__gridwellTest.errors())).notices.find((x: any) => x.source === 'trace');
    file = /logs dumped to (\S+)/.exec(n?.message ?? '')?.[1] ?? '';
    return file;
  }, { timeout: 20_000 }).not.toBe('');
  const lines = readDump(file);
  const st = lines.filter((r) => r.src === 'client' && r.kind === 'stats').at(-1)?.kv ?? {};
  const url = Object.fromEntries(['frames', 'ms', 'max_ms', 'bytes'].map((k) => [k, st[`url_mirror_${k}`]]));
  const procs = lines.filter((r) => r.src === 'main' && r.kind === 'process').map((r) => [r.msg, r.kv?.mem_kb, r.kv?.panes]);
  console.log(`[mirror-need] url mirror ${JSON.stringify(url)}, processes ${JSON.stringify(procs)}`);
  expect(Number(url.frames), 'the page counts the url mirror frames').toBeGreaterThan(0);
  await gw.focusPane(await paneOf(below.id));

  // Leaving the live pane empties the set, and the pump stops.
  await gw.middleClickPane();
  await expect.poll(() => liveIn(below.id)).toBe(false);
  await gw.waitIdle();
  const after = await mirrorCalls();
  await window.waitForTimeout(c.shellMirrorMs * 8);
  expect(await mirrorCalls(), 'the pump ran on with nothing live').toBe(after);
});


test('a live shell snapshots only at a park and while another pane shows it @timing', async ({ gw, home, window }) => {
  const c = await gw.cadences();
  await gw.enterSource('home');
  await gw.splitFocusedPaneVertical();
  const a = await gw.focused();
  const b = (await gw.panes()).find((p) => p.id !== a.id)!;

  // The other pane leaves the home grid first, into a door, so nothing but
  // the shell's own pane draws the shell.
  await gw.focusPane(b);
  const bcx = Math.round(b.cx);
  const bcy = Math.round(b.cy);
  await gw.openMenu();
  await gw.dragCreate('door', bcx, bcy);
  await gw.descendCell(bcx, bcy);
  const bIn = (await gw.panes()).find((p) => p.id === b.id)!;
  expect(bIn.gridID, 'the other pane is in the door').not.toBe(a.gridID);

  await gw.focusPane((await gw.panes()).find((p) => p.id === a.id)!);
  const cx = Math.round(a.cx);
  const cy = Math.round(a.cy) + 2;
  await gw.openMenu();
  await gw.dragCreate('shell', cx, cy);
  await gw.descendCell(cx, cy); // the drop lands bare; the descent creates the tmux
  await expect.poll(async () => (await gw.focused()).textFocus, { timeout: 15_000 }).not.toBe('');
  await gw.shellAttached();

  // Alone: the terminal repaints as it is typed into, and nothing else draws
  // the tile, so nothing is snapshotted.
  const alone = await gw.shellMirrors();
  await window.keyboard.type('echo alone');
  await window.keyboard.press('Enter');
  await window.waitForTimeout(c.shellMirrorMs * 8);
  expect(await gw.shellMirrors(), 'a lone live shell was snapshotted').toBe(alone);

  // The + menu on the other pane parks the overlay, and the shell's own pane
  // then draws the preview: one snapshot, taken at the park.
  await gw.focusPane((await gw.panes()).find((p) => p.id === b.id)!);
  await gw.openMenu();
  await expect.poll(() => gw.shellMirrors(), { message: 'the park took the preview' }).toBe(alone + 1);
  await window.waitForTimeout(c.shellMirrorMs * 4);
  expect(await gw.shellMirrors(), 'and only that one').toBe(alone + 1);
  const menu = await gw.menu();
  await window.mouse.click(menu.plusX, menu.plusY);
  await expect.poll(async () => (await gw.menu()).open).toBe(false);

  // The other pane comes back to the home grid, where the shell's preview is
  // drawn: joining the mirrored set takes the preview, and a repaint takes it
  // again.
  const joined = await gw.shellMirrors();
  await gw.ascendViaCrumb();
  await expect.poll(() => gw.shellMirrors(), { message: 'joining took the preview' }).toBeGreaterThan(joined);
  const aNow = (await gw.panes()).find((p) => p.id === a.id)!;
  await window.mouse.click(aNow.x + aNow.w / 2, aNow.y + aNow.h / 2);
  await expect.poll(async () => (await gw.focused()).id).toBe(a.id);
  await gw.waitIdle();
  const shown = await gw.shellMirrors();
  await window.keyboard.type('echo mirrored');
  await window.keyboard.press('Enter');
  await expect.poll(() => gw.shellMirrors(), { message: 'the repaint was mirrored' }).toBeGreaterThan(shown);

  // Every repaint's encode is toBlob's, off the main thread, so no frame of
  // the run is a synchronous encode, and a frame's main-thread cost, from
  // the page's stats record, is far under a synchronous encode of the same
  // canvas. Both still read the canvas back on the main thread, and in some
  // sessions that read costs two to three times as much for seconds at a
  // time, so each synchronous encode is timed inside the run, after a
  // repaint and before the mirror's: timed after the run, one could miss the
  // state every frame was in.
  const token = await loginToken(gw.origin, homePassword(home));
  const mirrorStats = async () => clientStats((await dumpNow(window, gw.origin, token)).lines) ?? {};
  const st0 = await mirrorStats();
  const sync0 = await gw.shellSyncEncodes();
  const syncMs: number[] = [];
  for (let i = 0; i < 6; i++) {
    await window.keyboard.type(' ');
    await window.waitForTimeout(120);
    syncMs.push(await window.evaluate(() => {
      const c = Array.from(document.querySelectorAll('.xterm canvas')).find((x) => x.className === '') as HTMLCanvasElement;
      const start = performance.now();
      c.toDataURL('image/jpeg', 0.85);
      return performance.now() - start;
    }));
    await window.keyboard.press('Control+U');
    await window.keyboard.type(`seq 1 ${40 + i}`);
    await window.keyboard.press('Enter');
    await window.waitForTimeout(c.shellMirrorMs * 2);
  }
  await gw.waitIdle();
  const st1 = await mirrorStats();
  const frames = Number(st1.shell_mirror_frames) - Number(st0.shell_mirror_frames);
  const perFrame = (Number(st1.shell_mirror_ms) - Number(st0.shell_mirror_ms)) / frames;
  const sync = syncMs.reduce((p, q) => p + q, 0) / syncMs.length;
  console.log(`[mirror-need] shell mirror ${frames} frames, ${perFrame.toFixed(1)} ms each on the main thread, a synchronous encode ${sync.toFixed(1)} ms, ${Math.round((Number(st1.shell_mirror_bytes) - Number(st0.shell_mirror_bytes)) / frames)} bytes each`);
  expect(frames, 'the repaints were mirrored').toBeGreaterThan(2);
  expect(await gw.shellSyncEncodes(), 'a repaint was encoded on the main thread').toBe(sync0);
  expect(perFrame, 'a mirror frame held the main thread for an encode').toBeLessThan(sync * 0.75);

  // Idle, its cursor blinking in the focused pane, the shell changes nothing
  // another pane shows but the cursor, so it is not snapshotted again.
  await window.waitForTimeout(c.shellMirrorMs * 4);
  const blinking = await window.evaluate(() =>
    document.hasFocus() && !!document.activeElement?.classList.contains('xterm-helper-textarea'));
  expect(blinking, "the terminal has the page's focus, so its cursor blinks").toBe(true);
  const idle = await gw.shellMirrors();
  await window.waitForTimeout(c.shellMirrorMs * 12);
  expect(await gw.shellMirrors(), 'an idle shell was snapshotted as its cursor blinked').toBe(idle);

  // The mirror already encoded the frame on the canvas, so the capture the
  // close writes is that JPEG, not encoded again.
  const leaving = await gw.shellEncodes();
  await gw.ascendViaCrumb();
  await expect.poll(async () => (await gw.focused()).textFocus).toBe('');
  await gw.waitIdle();
  expect(await gw.shellEncodes(), 'the close encoded a frame already encoded').toBe(leaving);

  // Delete the tile so its tmux dies before teardown.
  await gw.deleteTileCell(cx, cy);
});

