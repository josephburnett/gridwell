import { test, expect } from './fixtures';
import { homePassword } from '../e2e/fixtures';
import { Agent, holding } from '../e2e/agent';
import { createText, createTile, getGrid, tileAt } from '../e2e/oracle';

// In the browser client an agent holding the screen acts as on the desktop
// (see e2e/agent-press.spec.ts): its press descends, its drag moves a tile,
// and its right-drop onto a shell is refused with the reason.
test('an agent presses, drags and is refused a shell in the browser', async ({ gw, serve, window }) => {
  await gw.enterSource('home');
  const f = await gw.focused();
  const cx = Math.round(f.cx);
  const cy = Math.round(f.cy);
  const door = await createTile(serve.origin, f.gridID, 'door', cx, cy);
  const text = await createText(serve.origin, f.gridID, cx + 2, cy, 'carried\n');
  const shell = await createTile(serve.origin, f.gridID, 'shell', cx + 2, cy + 2);
  await gw.waitClientTileAt(f.id, cx + 2, cy + 2, shell.id);
  await gw.waitIdle();
  const h = await holding(window, new Agent(serve.origin, homePassword(serve.home)));

  await h.press({ pane: f.id, tile: text.id }, { to: { pane: f.id, cell: { x: cx + 3, y: cy } } });
  await expect.poll(async () => tileAt(await getGrid(serve.origin, f.gridID), 'text', cx + 3, cy)?.id).toBe(text.id);
  await expect(h.press({ pane: f.id, tile: text.id }, { button: 'right', to: { pane: f.id, tile: shell.id } })).rejects.toThrow(
    /an agent does not paste into a shell/,
  );
  const s = await h.press({ pane: f.id, tile: door.id });
  expect(s.panes.find((p: any) => p.id === f.id).path).toEqual([door.id]);
  await h.release();
  await expect(window.locator('#gw-control-box')).toHaveCount(0);
});
