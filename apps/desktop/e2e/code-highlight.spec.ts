import { test, expect } from './fixtures';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { makeRunDir } from './homes';
import { tileAt } from './oracle';

// The rendered view colours code (Joe, 2026-12-07: "I would like syntax
// highlighting with color on rendered files."): a source file, which presents
// as code, and a markdown fence that names its language. One rendering
// (textedit.RenderedHTML) is what the focused overlay, an unfocused pane's
// picture and a grid preview all show, in the theme's token colours
// (markdown.codeTokens), and colouring writes nothing.

const ROOT = makeRunDir();
test.use({ filesRoots: [{ root: ROOT, label: 'code' }] });

const GO = 'package main\n\n// a comment\nfunc main() {\n\tprintln("a string")\n}\n';
const MD = '# Notes\n\n```go\n// a comment\nfunc main() { println("a string") }\n```\n';
const ROLES = { keyword: 'code-keyword', string: 'code-string', comment: 'code-comment' } as const;

// The palette's hex for each role, and the rgb the page resolves it to, read
// from the custom properties the theme writes (theme.Palette.CSSVars).
async function palette(window: any): Promise<Record<string, { hex: string; rgb: string }>> {
  return window.evaluate((roles: Record<string, string>) => {
    const out: Record<string, { hex: string; rgb: string }> = {};
    const probe = document.createElement('span');
    document.body.appendChild(probe);
    for (const [k, v] of Object.entries({ ...roles, fg: 'doc-fg' })) {
      probe.style.color = `var(--gw-${v})`;
      out[k] = {
        hex: getComputedStyle(document.documentElement).getPropertyValue(`--gw-${v}`).trim(),
        rgb: getComputedStyle(probe).color,
      };
    }
    probe.remove();
    return out;
  }, ROLES);
}

// The computed colour of each role's first token in the overlay, inside sel.
async function overlayColours(window: any, sel: string): Promise<Record<string, string>> {
  return window.evaluate(
    ([s, roles]: [string, string[]]) => {
      const v = document.getElementById('gw-rendered-view')!;
      const out: Record<string, string> = {};
      for (const r of roles) {
        const el = v.querySelector(`${s} .hljs-${r}`);
        out[r] = el ? getComputedStyle(el).color : '';
      }
      return out;
    },
    [sel, Object.keys(ROLES)] as [string, string[]],
  );
}

const painted = (window: any): Promise<Record<string, string>> =>
  window.evaluate(() => (window as any).__gridwellTest.paintedText());

// A picture is coloured: a raster whose document carries each role's token
// and whose sheet colours it in the palette's hex.
async function expectColouredPicture(window: any, key: string, what: string) {
  const pal = await palette(window);
  await expect
    .poll(async () => {
      const p = (await painted(window))[key] ?? '';
      if (!p.startsWith('raster:')) return `not a raster: ${p.slice(0, 40)}`;
      for (const r of Object.keys(ROLES)) {
        if (!p.includes(`class="hljs-${r}"`)) return `no ${r} token`;
        if (!new RegExp(`\\.hljs-${r}[^{]*\\{ color: ${pal[r].hex}; \\}`).test(p)) return `${r} not ${pal[r].hex}`;
      }
      return 'coloured';
    }, { timeout: 15_000, message: what })
    .toBe('coloured');
}

async function expectColouredOverlay(window: any, sel: string) {
  await expect(window.locator('#gw-rendered-view')).toBeVisible();
  const pal = await palette(window);
  const got = await overlayColours(window, sel);
  for (const r of Object.keys(ROLES)) {
    expect(got[r], `the overlay's ${r} is the palette's`).toBe(pal[r].rgb);
    expect(got[r], `the overlay's ${r} is not the text's colour`).not.toBe(pal.fg.rgb);
  }
}

async function wearLight(gw: any, window: any): Promise<void> {
  await window.evaluate(() => localStorage.setItem('gridwell.theme', 'light'));
  await window.reload();
  await window.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
  await gw.waitIdle();
  await expect.poll(() => gw.theme(), { timeout: 20_000 }).toBe('light');
}

for (const th of ['dark', 'light']) {
  test(`a source file renders coloured in the overlay, a pane's picture and the grid (${th})`, async ({ gw, window }) => {
    const name = `hl-${th}.go`;
    const file = path.join(ROOT, name);
    fs.writeFileSync(file, GO);
    if (th === 'light') await wearLight(gw, window);
    await gw.enterSource('code (files)');
    const f = await gw.focused();
    const tile = ((await gw.getGrid(f.gridID)).tiles ?? []).find((t) => t.altText === name)!;
    expect((tile as { textPresentation?: string }).textPresentation, 'a .go file is code').toBe('code');

    await gw.descendCell(Number(tile.x ?? 0), Number(tile.y ?? 0));
    await expect.poll(() => gw.barSlot(), { message: 'a code file has the rendered/raw toggle' }).toBe('texttoggle');
    await expect.poll(async () => gw.textareaValue(), { message: 'a writable code file opens raw' }).toBe(GO);
    await gw.toggleTextMode();
    await expect.poll(async () => (await gw.focused()).textMode).toBe('rendered');
    await expectColouredOverlay(window, 'pre.gw-plain');

    // The pane focus leaves paints the same document as a picture.
    await gw.splitFocusedPaneVertical();
    const [left, right] = (await gw.panes()).slice().sort((a: any, b: any) => a.x - b.x);
    await gw.focusPane(right);
    await expectColouredPicture(window, 'pane:' + left.id, "the unfocused pane's picture");

    // Left in rendered mode, the file previews coloured on its grid.
    await gw.focusPane((await gw.panes()).find((p: any) => p.id === left.id)!);
    await gw.ascendViaCrumb();
    await expectColouredPicture(window, tile.id, 'the grid preview');

    // Colouring is presentation: the bytes, their stamp and the version are
    // what they were, and only the toggle's mode was written.
    const after = ((await gw.getGrid(f.gridID)).tiles ?? []).find((t) => t.id === tile.id)!;
    expect(fs.readFileSync(file, 'utf8')).toBe(GO);
    expect(after.contentStamp, 'the content stamp').toBe(tile.contentStamp);
    expect(Number(after.version ?? 0), 'the version').toBe(Number(tile.version ?? 0));
    expect(after.textMode, 'the mode the toggle left').toBe('rendered');
  });

  test(`a markdown fence that names its language renders coloured (${th})`, async ({ gw, window }) => {
    if (th === 'light') await wearLight(gw, window);
    await gw.enterSource('home');
    const f = await gw.focused();
    const cx = Math.round(f.cx);
    const cy = Math.round(f.cy);
    await gw.openMenu();
    await gw.dragCreate('markdown', cx, cy);
    const tile = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
    await gw.descendCell(cx, cy);
    await gw.pasteText(MD);
    await expect.poll(() => gw.getTileContent(tile.id), { timeout: 10_000 }).toBe(MD);
    const version = Number(tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!.version ?? 0);
    await gw.toggleTextMode();
    await expectColouredOverlay(window, 'code.language-go');
    await gw.ascendViaCrumb();
    await expectColouredPicture(window, tile.id, 'the grid preview');
    const after = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
    expect(Number(after.version ?? 0), 'colouring bumps no version').toBe(version);
    expect(await gw.getTileContent(tile.id)).toBe(MD);
  });
}
