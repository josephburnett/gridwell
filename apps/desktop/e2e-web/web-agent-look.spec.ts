import { test, expect } from './fixtures';
import { homePassword } from '../e2e/fixtures';
import { Agent } from '../e2e/agent';
import { createText } from '../e2e/oracle';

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
