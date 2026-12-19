import { test, expect } from './fixtures';
import { homePassword } from './fixtures';
import { Agent, AgentRefusal } from './agent';
import { createText } from './oracle';

// An agent looks over the user's shoulder (CLAUDE.md, Experience, sessions):
// look, through the MCP API with the web password as its bearer, answers what
// the screen draws, from the paint's own records (client/sight), and shows
// nothing on the screen. What it says is what the page shows: the panes, a
// tile at its rect, the bar's crumbs, the keyboard's owner.
test('look answers what the screen draws', async ({ gw, window, home }) => {
  const origin = new URL(window.url()).origin;
  const agent = new Agent(origin, homePassword(home));
  await gw.enterSource('home');
  const p = await gw.focused();
  const cx = Math.round(p.cx);
  const cy = Math.round(p.cy);
  const tile = await createText(origin, p.gridID, cx, cy, 'seen by an agent\n');
  await gw.waitClientTileAt(p.id, cx, cy, tile.id);
  await gw.waitIdle();

  const session = await agent.session();
  const seen = await agent.call('look', { session });

  const panes = await gw.panes();
  expect(seen.panes.map((x: any) => x.id).sort()).toEqual(panes.map((x) => x.id).sort());
  const sp = seen.panes.find((x: any) => x.id === p.id);
  expect(sp.focused).toBe(true);
  expect(sp.grid).toBe(p.gridID);
  expect(sp.rect).toEqual({ x: p.x, y: p.y, w: p.w, h: p.h });

  const st = sp.tiles.find((t: any) => t.id === tile.id);
  expect(st, 'the tile is in the sight').toBeTruthy();
  expect(st.kind).toBe('text');
  expect(st.name).toBe('seen by an agent');
  expect(st.family).toBe('text');
  const centre = await gw.cellCenter(p.id, cx, cy);
  expect(centre.x).toBeGreaterThan(st.rect.x);
  expect(centre.x).toBeLessThan(st.rect.x + st.rect.w);
  expect(centre.y).toBeGreaterThan(st.rect.y);
  expect(centre.y).toBeLessThan(st.rect.y + st.rect.h);

  const bar = await gw.bar();
  expect(seen.bar.crumbs.length).toBe(bar.segments.length);
  expect(seen.bar.rect.y).toBe(bar.top);

  const kb = await window.evaluate(() => (window as any).__gridwellTest.keyboard());
  expect(seen.keyboard).toEqual({ owner: kb.owner, pane: kb.pane });
  expect(seen.control).toEqual({ state: 'free' });

  // A screen nobody shows is refused with the reason.
  await expect(agent.call('look', { session: 'nobody' })).rejects.toThrow(AgentRefusal);
  await expect(agent.call('look', { session: 'nobody' })).rejects.toThrow(/no screen/);
});
