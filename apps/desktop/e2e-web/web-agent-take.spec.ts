import { test, expect } from './fixtures';
import { homePassword } from '../e2e/fixtures';
import { Agent } from '../e2e/agent';

// In the browser client a take asks and is handed over as on the desktop
// (see e2e/agent-take.spec.ts), and a finger's tap anywhere takes the screen
// back, as a mouse's press does.
test('a finger takes the screen back with a tap on the grid', async ({ gw, serve, window }) => {
  const agent = new Agent(serve.origin, homePassword(serve.home));
  await gw.waitIdle();
  const session = await agent.session();
  const take = agent.call('take', { session, name: 'Claude' });
  await window.locator('#gw-control-ask').waitFor({ timeout: 10_000 });
  await window.locator('#gw-control-approve').tap();
  const { lease } = await take;
  await expect(window.locator('#gw-control-box')).toHaveCount(1);
  const p = await gw.focused();
  await window.touchscreen.tap(p.x + p.w / 2, p.y + p.h / 2);
  await expect(window.locator('#gw-control-box')).toHaveCount(0);
  await expect(agent.call('release', { session, lease })).rejects.toThrow(/not handed/);
});
