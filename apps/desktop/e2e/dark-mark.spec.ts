import { test, expect } from './fixtures';
import { createLeafLink, disableSource, getTile, setTextScroll, updateText } from './oracle';

// A text whose body nothing here holds and whose source is not answering is
// drawn as the dark mark, a cloud struck through, on its grid and in the pane
// descended into it, and never as an empty document with an editor over it
// (Joe, 2026-12-20: "how about a generic offline icon instead. no one wants to
// read all that ai generated text"). The node holds a far body only once a
// read of it ends clean and drops it on a write, so a body written through
// the API is held by neither while the client's ReadContent is held, which
// disable-source-writes.spec.ts's reproduction does too.

test.use({ extraNodes: ['second'], farCut: true });

const DARK = 'dark mark';

const painted = (window: any): Promise<Record<string, string>> =>
  window.evaluate(() => (window as any).__gridwellTest.paintedText());

// A far note holding words, its version held by the client, every body read
// held from here on until release.
async function farNote(gw: any, window: any, name: string, cx: number, cy: number, mode: string) {
  const f = await gw.focused();
  const note = await createLeafLink(gw.origin, f.gridID, '', name, cx, cy);
  await updateText(gw.origin, note.id, Number(note.version ?? 0), 'far words\n');
  await setTextScroll(gw.origin, note.id, { x: 0, y: 0, w: 0, h: 0, mode });
  await gw.waitClientTileAt(f.id, cx, cy, note.id);
  const written = `v${Number((await getTile(gw.origin, note.id)).version ?? 0)} `;
  await expect
    .poll(() => window.evaluate((id: string) => (window as any).__gridwellTest.gridSigs(id), f.gridID).then((s: any) => String(s[note.id] ?? '')))
    .toMatch(new RegExp(`^${written}`));
  return note;
}

async function holdBodyReads(window: any): Promise<() => Promise<void>> {
  const held: { continue(): Promise<void> }[] = [];
  await window.route('**/gridwell.v1.Gridwell/ReadContent', (r: any) => {
    held.push(r);
  });
  return async () => {
    await window.unroute('**/gridwell.v1.Gridwell/ReadContent');
    // A read the health change cancelled is already done with.
    for (const r of held) await r.continue().catch(() => {});
  };
}

test('a far text not held from a disabled source is the dark mark, an empty one held is empty', async ({ gw, window }) => {
  await gw.enterSource('second');
  const far = (await gw.sources()).find((p) => p.label === 'second')!;
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy) - 1];
  // An empty note whose body the client reads before anything is held.
  const empty = await createLeafLink(gw.origin, f.gridID, '', 'empty.md', cx + 2, cy);
  await gw.waitClientTileAt(f.id, cx + 2, cy, empty.id);
  await expect.poll(async () => empty.id in (await painted(window)), { message: 'the empty body is read' }).toBe(true);
  // A body the client holds and the node does not: the client's own save,
  // which the node's cache drops (sourcecache WriteContent).
  const typed = await createLeafLink(gw.origin, f.gridID, '', 'typed.txt', cx - 2, cy);
  await setTextScroll(gw.origin, typed.id, { x: 0, y: 0, w: 0, h: 0, mode: 'text' });
  await gw.waitClientTileAt(f.id, cx - 2, cy, typed.id);
  await gw.descendCell(cx - 2, cy);
  await expect(window.locator('#gw-text-editor')).toBeVisible({ timeout: 10_000 });
  await gw.typeText('typed words');
  await expect
    .poll(async () => Number((await getTile(gw.origin, typed.id)).version ?? 0), { message: 'the save lands', timeout: 15_000 })
    .toBeGreaterThan(Number(typed.version ?? 0));
  await gw.ascendViaCrumb();

  const release = await holdBodyReads(window);
  const note = await farNote(gw, window, 'notes.md', cx, cy, 'rendered');
  await gw.waitIdle();
  await disableSource(gw.origin, far.uuid);
  await expect.poll(async () => (await gw.focused()).cached, { timeout: 15_000 }).toBe(true);
  await release();

  await expect.poll(async () => (await painted(window))[note.id], { timeout: 10_000 }).toBe(DARK);
  expect((await painted(window))[empty.id], 'an empty body held looks empty').not.toBe(DARK);

  // A descent shows what the client holds; it does not drop it to read again.
  const shownIn = async (): Promise<string> =>
    window.evaluate(() => {
      const ed = document.getElementById('gw-text-editor') as HTMLTextAreaElement | null;
      const v = document.getElementById('gw-rendered-view');
      if (ed && ed.style.display !== 'none') return 'editor:' + ed.value;
      if (v && v.style.display !== 'none') return 'rendered:' + (v.textContent ?? '');
      return '';
    });
  await gw.descendCell(cx - 2, cy);
  await expect.poll(async () => (await gw.focused()).textFocus).toBe(typed.id);
  const p0 = (await gw.focused()).id;
  await expect
    .poll(async () => (await painted(window))['pane:' + p0] + '|' + (await shownIn()), { timeout: 10_000 })
    .toContain('typed words');
  expect((await painted(window))['pane:' + p0]).not.toBe(DARK);
  await gw.ascendViaCrumb();
  await gw.descendCell(cx + 2, cy);
  await expect.poll(async () => (await gw.focused()).textFocus).toBe(empty.id);
  await gw.waitIdle();
  expect((await painted(window))['pane:' + p0], 'an empty body held is an empty pane').not.toBe(DARK);
  await gw.ascendViaCrumb();

  await gw.descendCell(cx, cy);
  await expect.poll(async () => (await gw.focused()).textFocus).toBe(note.id);
  const pane = (await gw.focused()).id;
  await expect.poll(async () => (await painted(window))['pane:' + pane], { timeout: 10_000 }).toBe(DARK);
  await expect(window.locator('#gw-rendered-view'), 'no empty document over the mark').toBeHidden();
  await expect(window.locator('#gw-text-editor'), 'no editor over the mark').toBeHidden();
});

test('a far text not held from a dark connection is the dark mark until it answers', async ({ gw, window, farLinks }) => {
  await gw.enterSource('second');
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy) - 1];
  const release = await holdBodyReads(window);
  const note = await farNote(gw, window, 'notes.md', cx, cy, 'text');
  await gw.waitIdle();
  farLinks.cut('second');
  await expect.poll(async () => (await gw.focused()).cached, { timeout: 15_000 }).toBe(true);
  await release();

  await expect.poll(async () => (await painted(window))[note.id], { timeout: 10_000 }).toBe(DARK);
  await gw.descendCell(cx, cy);
  await expect.poll(async () => (await gw.focused()).textFocus).toBe(note.id);
  const pane = (await gw.focused()).id;
  await expect.poll(async () => (await painted(window))['pane:' + pane], { timeout: 10_000 }).toBe(DARK);
  // A row of a dark source takes edits, so only the mark keeps the editor
  // off a body it never read.
  await expect(window.locator('#gw-text-editor'), 'no editor over the mark').toBeHidden();
  await window.keyboard.type('typed');
  expect(await window.evaluate(() => (window as any).__gridwellTest.outbox()), 'no save parked').toEqual([]);

  farLinks.mend('second');
  await expect.poll(async () => (await gw.focused()).cached, { timeout: 30_000 }).toBe(false);
  await expect(window.locator('#gw-text-editor'), 'the body replaces the mark').toHaveValue('far words\n', { timeout: 15_000 });
});
