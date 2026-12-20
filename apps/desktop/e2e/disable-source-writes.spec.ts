import { test, expect } from './fixtures';
import { createLeafLink, disableSource, getTile, getTileContent, updateText } from './oracle';

// A disabled source is read-only until the node restarts, and that is a
// verdict, not an outage (gwerr.SourceDisabled): a far node that answered once
// and is cached here is switched off with its home on screen. Panning it posts
// a framing write the node refuses, which the client drops without a notice
// and never parks for the backstop to re-post; its text opens with no editor
// and the bar says why, from the node's stamp (Tile.read_only).
//
// The node holds a far body only once a read of it ends clean, and drops it on
// a write, so its text's body is read through the node before the disable;
// the client's own reads are held until after it, so the descent shows the
// body the node holds and not one the client happened to read in time.

test.use({ extraNodes: ['second'] });

test('a disabled far node reads read-only and its writes are dropped, not retried', async ({ gw, window }) => {
  const framingErrors: string[] = [];
  window.on('console', (m) => {
    if (m.type() === 'error' && m.text().includes('SetFraming')) framingErrors.push(m.text());
  });
  await gw.enterSource('second');
  const far = (await gw.sources()).find((p) => p.label === 'second')!;
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy) - 1];
  const held: { continue(): Promise<void> }[] = [];
  await window.route('**/gridwell.v1.Gridwell/ReadContent', (r) => {
    held.push(r);
  });
  // A plain text tile: CreateTile with no link target.
  const note = await createLeafLink(gw.origin, f.gridID, '', 'notes.md', cx, cy);
  await updateText(gw.origin, note.id, Number(note.version ?? 0), 'far words\n');
  await gw.waitClientTileAt(f.id, cx, cy, note.id);
  // The write's echo has folded into the node's rows once the client holds
  // its version, so no fold refuses the read that fills the node's body.
  const written = `v${Number((await getTile(gw.origin, note.id)).version ?? 0)} `;
  await expect
    .poll(() => window.evaluate((id) => (window as any).__gridwellTest.gridSigs(id), f.gridID).then((s) => String(s[note.id] ?? '')))
    .toMatch(new RegExp(`^${written}`));
  expect(await getTileContent(gw.origin, note.id), 'the node reads the far body').toBe('far words\n');
  await gw.waitIdle();
  // Six backstop ticks fit in the quiet window below.
  await window.evaluate(() => (window as any).__gridwellTest.setBackstopMs(500));

  const reads = await gw.watchGridReads();
  await disableSource(gw.origin, far.uuid);
  await window.unroute('**/gridwell.v1.Gridwell/ReadContent');
  for (const r of held) await r.continue();
  await expect
    .poll(() => reads.of(f.gridID), { message: 'the view showing the far home reads it again', timeout: 15_000 })
    .toBeGreaterThan(0);
  await reads.stop();
  await gw.waitIdle();

  const posts = () =>
    window.evaluate(() => Number((window as any).__gridwellTest.persistPosts().SetFraming ?? 0));
  const before = await posts();
  await gw.panFocusedGrid(cx + 2, cy + 2, cx + 1, cy + 1);
  await expect.poll(posts, { message: 'the pan posts its framing', timeout: 10_000 }).toBeGreaterThan(before);
  await gw.waitIdle();
  await window.waitForTimeout(3_000);
  expect(await window.evaluate(() => (window as any).__gridwellTest.outbox()), 'nothing parked').toEqual([]);
  const notices = async () =>
    ((await window.evaluate(() => (window as any).__gridwellTest.errors())).notices ?? []) as { source: string }[];
  expect((await notices()).filter((n) => n.source.startsWith('rpc:')), 'no error notice').toEqual([]);
  expect(framingErrors, 'no SetFraming error in the console').toEqual([]);
  expect(await posts(), 'the backstop re-posted nothing').toBe(before + 1);

  // The text the node stamped read-only opens with no editor and says why.
  const g = await gw.focused();
  const tile = (await gw.getGrid(g.gridID)).tiles!.find((t) => t.id === note.id)!;
  await gw.descendCell(Number(tile.x ?? 0), Number(tile.y ?? 0));
  await expect.poll(async () => (await gw.focused()).textFocus).toBe(note.id);
  await expect
    .poll(
      () =>
        window.evaluate(() => {
          const v = document.getElementById('gw-rendered-view');
          return v && v.style.display !== 'none' ? v.textContent ?? '' : '';
        }),
      { timeout: 10_000 },
    )
    .toContain('far words');
  await expect(window.locator('#gw-text-editor'), 'no editor on a disabled source').toBeHidden();
  await expect
    .poll(async () => (await gw.barName()).label, { timeout: 10_000 })
    .toMatch(/read-only: second is disabled until the node restarts/);
  await window.keyboard.type('typed');
  await gw.waitIdle();
  expect(await gw.textareaInfo(), 'typing opened an editor').toBeNull();
  expect(await window.evaluate(() => (window as any).__gridwellTest.outbox()), 'no save parked').toEqual([]);
  expect((await notices()).filter((n) => n.source.includes('WriteContent') || n.source === 'textsave')).toEqual([]);
});

// A select claims nothing, so only a verdict refuses one: on a disabled far
// grid it is drawn from the press, refused, and taken down without a notice
// or a parked retry (cache.SelectionRefused).
test('a select on a disabled far grid is drawn, refused and taken down', async ({ gw, window }) => {
  await gw.enterSource('second');
  const far = (await gw.sources()).find((p) => p.label === 'second')!;
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy) - 1];
  const note = await createLeafLink(gw.origin, f.gridID, '', 'pick.md', cx, cy);
  await gw.waitClientTileAt(f.id, cx, cy, note.id);
  await gw.waitIdle();

  const reads = await gw.watchGridReads();
  await disableSource(gw.origin, far.uuid);
  await expect
    .poll(() => reads.of(f.gridID), { message: 'the view showing the far home reads it again', timeout: 15_000 })
    .toBeGreaterThan(0);
  await reads.stop();
  await gw.waitIdle();

  let sent = 0;
  await window.route('**/gridwell.v1.Gridwell/SetSelection', async (r) => {
    sent++;
    await r.continue();
  });
  const painted = async (): Promise<string[]> =>
    ((await window.evaluate(() => (window as any).__gridwellTest.selectionPainted()))[f.id] ?? []) as string[];
  const c = await gw.cellCenter(f.id, cx, cy);
  await window.keyboard.down('Shift');
  await window.mouse.click(c.x, c.y);
  await window.keyboard.up('Shift');
  await expect.poll(() => sent, { message: 'the select is posted', timeout: 10_000 }).toBeGreaterThan(0);
  await gw.waitIdle();
  await expect.poll(painted, { message: 'the refused select is taken down' }).toEqual([]);
  expect(await window.evaluate(() => (window as any).__gridwellTest.outbox()), 'nothing parked').toEqual([]);
  const notices = ((await window.evaluate(() => (window as any).__gridwellTest.errors())).notices ?? []) as {
    source: string;
  }[];
  expect(notices.filter((n) => n.source.startsWith('rpc:')), 'no error notice').toEqual([]);
});

// A copy onto a grid that takes no new tiles is refused before it is sent,
// and says why (Joe, 2026-11-19).
test('a copy onto a disabled far grid is refused with the reason', async ({ gw, window }) => {
  await gw.enterSource('second');
  const far = (await gw.sources()).find((p) => p.label === 'second')!;
  const f = await gw.focused();
  const [cx, cy] = [Math.round(f.cx), Math.round(f.cy) - 1];
  const note = await createLeafLink(gw.origin, f.gridID, '', 'copied.md', cx, cy);
  await gw.waitClientTileAt(f.id, cx, cy, note.id);
  await gw.waitIdle();

  const reads = await gw.watchGridReads();
  await disableSource(gw.origin, far.uuid);
  await expect
    .poll(() => reads.of(f.gridID), { message: 'the view showing the far home reads it again', timeout: 15_000 })
    .toBeGreaterThan(0);
  await reads.stop();
  await gw.waitIdle();

  let sent = 0;
  await window.route('**/gridwell.v1.Gridwell/CopyTile', async (r) => {
    sent++;
    await r.continue();
  });
  await gw.copyTileCell(cx, cy, cx + 2, cy);
  const messages = async (): Promise<string[]> =>
    ((await window.evaluate(() => (window as any).__gridwellTest.errors())).notices ?? []).map((n: any) => String(n.message));
  await expect.poll(messages).toContain('this grid takes no new tiles');
  expect(sent, 'no copy was sent').toBe(0);
});
