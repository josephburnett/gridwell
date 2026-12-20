import { test, expect } from './fixtures';
import { homePassword } from '../e2e/fixtures';
import { Agent, picturePixel } from '../e2e/agent';
import { createText, createTile } from '../e2e/oracle';

// look answers the browser client's screen as it answers the desktop's: the
// paint's own records, through the MCP API (see e2e/agent-look.spec.ts).
test('look answers what the browser screen draws', async ({ gw, serve, window }) => {
  const agent = new Agent(serve.origin, homePassword(serve.home));
  await gw.waitIdle();
  const p = await gw.focused();
  const cx = Math.round(p.cx);
  const cy = Math.round(p.cy);
  const tile = await createText(serve.origin, p.gridID, cx, cy, 'seen in a browser\n');
  await gw.waitClientTileAt(p.id, cx, cy, tile.id);
  await gw.waitIdle();

  const seen = await agent.call('look', { session: await agent.session() });
  const sp = seen.panes.find((x: any) => x.id === p.id);
  expect(sp.rect).toEqual({ x: p.x, y: p.y, w: p.w, h: p.h });
  const st = sp.tiles.find((t: any) => t.id === tile.id);
  expect(st?.name).toBe('seen in a browser');
  const centre = await gw.cellCenter(p.id, cx, cy);
  expect(centre.x).toBeGreaterThan(st.rect.x);
  expect(centre.x).toBeLessThan(st.rect.x + st.rect.w);
  const kb = await window.evaluate(() => (window as any).__gridwellTest.keyboard());
  expect(seen.keyboard.owner).toBe(kb.owner);
  expect(seen.bar.crumbs.length).toBe((await gw.bar()).segments.length);
});

// In a browser the picture is the canvas: what the page's HTML draws over it
// is a hole with the reason, and a live terminal is masked, a hole too.
test("look's picture in a browser is the canvas, and says what it does not show", async ({ gw, serve, window }) => {
  const agent = new Agent(serve.origin, homePassword(serve.home));
  await gw.waitIdle();
  const p = await gw.focused();
  const cx = Math.round(p.cx);
  const cy = Math.round(p.cy);
  const shell = await createTile(serve.origin, p.gridID, 'shell', cx, cy);
  await gw.waitClientTileAt(p.id, cx, cy, shell.id);
  await gw.descendCell(cx, cy);
  await gw.shellAttached();
  await gw.waitIdle();

  const { sight, jpegBase64 } = await agent.picture(await agent.session());
  const pic = sight.picture;
  const dpr = await window.evaluate(() => globalThis.devicePixelRatio);
  expect(pic.scale).toBeCloseTo(Math.min(dpr, 1568 / Math.max(sight.width, sight.height)), 6);
  const live = sight.panes.find((x: any) => x.id === p.id).live;
  expect(live.kind).toBe('terminal');
  const term = (pic.holes ?? []).find((h: any) => h.what === `terminal in pane ${p.id}`);
  expect(term?.rect).toEqual(live.rect);
  expect(term?.why).toMatch(/shells are not reachable by an agent/);
  const mid = await picturePixel(window, jpegBase64, (live.rect.x + live.rect.w / 2) * pic.scale, (live.rect.y + live.rect.h / 2) * pic.scale);
  expect(mid.w).toBe(pic.width);
  expect(mid.rgb.every((v) => v < 16), `the terminal is not masked: ${mid.rgb}`).toBe(true);
});
