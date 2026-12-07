import { test, expect } from './fixtures';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { makeRunDir } from '../e2e/homes';
import { tileAt } from '../e2e/oracle';

// The browser client colours code as the desktop does
// (e2e/code-highlight.spec.ts): the page loads the same highlight.js, and a
// source file and a markdown fence render in the theme's token colours, in
// the overlay and in the picture a pane paints once focus leaves it.

const ROOT = makeRunDir();
test.use({ filesRoots: [{ root: ROOT, label: 'code' }] });

const ROLES = { keyword: 'code-keyword', string: 'code-string', comment: 'code-comment' };

// Each role's colour in the overlay, inside sel, and the palette's for it.
async function colours(window: any, sel: string): Promise<{ got: Record<string, string>; want: Record<string, string>; fg: string }> {
  return window.evaluate(
    ([s, roles]: [string, Record<string, string>]) => {
      const v = document.getElementById('gw-rendered-view')!;
      const probe = document.createElement('span');
      document.body.appendChild(probe);
      const resolve = (name: string) => {
        probe.style.color = `var(--gw-${name})`;
        return getComputedStyle(probe).color;
      };
      const got: Record<string, string> = {};
      const want: Record<string, string> = {};
      for (const [r, name] of Object.entries(roles)) {
        const el = v.querySelector(`${s} .hljs-${r}`);
        got[r] = el ? getComputedStyle(el).color : '';
        want[r] = resolve(name);
      }
      const fg = resolve('doc-fg');
      probe.remove();
      return { got, want, fg };
    },
    [sel, ROLES] as [string, Record<string, string>],
  );
}

async function expectColoured(window: any, sel: string) {
  await expect(window.locator('#gw-rendered-view')).toBeVisible();
  const { got, want, fg } = await colours(window, sel);
  for (const r of Object.keys(ROLES)) {
    expect(got[r], `${r} is the palette's`).toBe(want[r]);
    expect(got[r], `${r} is not the text's colour`).not.toBe(fg);
  }
}

test('a source file and a markdown fence render coloured in the browser', async ({ gw, window }) => {
  const GO = 'package main\n\n// a comment\nfunc main() { println("a string") }\n';
  fs.writeFileSync(path.join(ROOT, 'web.go'), GO);
  await gw.enterSource('code (files)');
  const g = await gw.focused();
  const file = ((await gw.getGrid(g.gridID)).tiles ?? []).find((t) => t.altText === 'web.go')!;
  await gw.descendCell(Number(file.x ?? 0), Number(file.y ?? 0));
  await expect.poll(() => gw.barSlot()).toBe('texttoggle');
  await gw.toggleTextMode();
  await expectColoured(window, 'pre.gw-plain');

  await gw.ascendViaCrumb();
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  await gw.openMenu();
  await gw.dragCreate('markdown', cx, cy);
  const tile = tileAt(await gw.getGrid(f.gridID), 'text', cx, cy)!;
  await gw.descendCell(cx, cy);
  await gw.typeText('```go\n// a comment\nfunc main() { println("a string") }\n```\n');
  await gw.toggleTextMode();
  await expectColoured(window, 'code.language-go');

  // The pane focus leaves paints the same coloured document.
  await gw.splitFocusedPaneVertical();
  await gw.waitIdle();
  const left = (await gw.panes()).find((p: any) => p.textFocus === tile.id)!;
  expect(left, 'the original pane keeps the descent').toBeTruthy();
  await expect
    .poll(async () => {
      const p: string = (await window.evaluate(() => (window as any).__gridwellTest.paintedText()))['pane:' + left.id] ?? '';
      return p.startsWith('raster:') && p.includes('class="hljs-keyword"') && p.includes('.hljs-keyword');
    }, { timeout: 15_000 })
    .toBe(true);
});
