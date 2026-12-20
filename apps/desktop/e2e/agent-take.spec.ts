import type { Page } from '@playwright/test';
import { test, expect, homePassword } from './fixtures';
import { Agent } from './agent';

// An agent takes a screen over only when the user says so (CLAUDE.md,
// Experience, sessions): take puts a popup naming it on that screen, the
// user's press on Approve hands it over under a lease, and an orange box
// goes round the whole screen while it holds it, over native url views too.
// The user takes it back with Esc, a press or a key of their own, which then
// acts as it always does, and closing the screen ends it.

function agentOf(window: Page, home: string): Agent {
  return new Agent(new URL(window.url()).origin, homePassword(home));
}

// take, its popup on screen: the call's lease or refusal.
async function asked(window: Page, agent: Agent, session: string, name = 'Claude'): Promise<{ take: Promise<string> }> {
  const take = agent.call('take', { session, name }).then(
    (out) => out.lease as string,
    (err) => `refused: ${err.message}`,
  );
  await expect.poll(() => shown(window, 'gw-control-ask'), { timeout: 10_000 }).toBe(true);
  // In an object: an async function returning the promise itself would wait
  // for it, and it waits for the press that follows.
  return { take };
}

async function held(window: Page, agent: Agent, session: string): Promise<string> {
  const { take } = await asked(window, agent, session);
  expect(await textOf(window, 'gw-control-ask')).toContain('Claude wants to take over this screen');
  await press(window, 'gw-control-approve');
  const lease = await take;
  expect(lease).toMatch(/^[0-9a-f]{32}$/);
  await expect.poll(() => shown(window, 'gw-control-box')).toBe(true);
  return lease;
}

const shown = (window: Page, id: string) => window.evaluate((id) => !!document.getElementById(id), id);

// press clicks the middle of the element id names with the mouse, a press
// the page trusts as the user's.
async function press(window: Page, id: string): Promise<void> {
  const r = await window.evaluate((id) => {
    const b = document.getElementById(id)!.getBoundingClientRect();
    return { x: b.left + b.width / 2, y: b.top + b.height / 2 };
  }, id);
  await window.mouse.click(r.x, r.y);
}

const textOf = (window: Page, id: string) => window.evaluate((id) => document.getElementById(id)?.textContent ?? '', id);

test('take asks, the press on Approve hands the screen over, and the box goes round it', async ({ electronApp, gw, window, home }) => {
  const agent = agentOf(window, home);
  await gw.enterSource('home');
  const p = await gw.focused();
  const cx = Math.round(p.cx);
  const cy = Math.round(p.cy);
  // A live url view, a native view over the page.
  await gw.openMenu();
  await gw.dragCreate('url', cx, cy);
  await gw.descendCell(cx, cy);
  await window.locator('#gw-url-modal.open').waitFor({ timeout: 5_000 });
  await window.fill('#gw-url-input', `${gw.origin}/wasm_exec.js`);
  await window.locator('#gw-url-form').evaluate((f: HTMLFormElement) => f.requestSubmit());
  await expect
    .poll(() => electronApp.evaluate((_e, id) => (globalThis as any).__gwRegistry.has(id) as boolean, p.id), { timeout: 15_000 })
    .toBe(true);
  await gw.waitIdle();

  const session = await agent.session();
  // Looking shows nothing on the screen.
  expect((await agent.call('look', { session })).control).toEqual({ state: 'free' });
  await expect.poll(() => shown(window, 'gw-control-box')).toBe(false);

  const lease = await held(window, agent, session);
  expect(await textOf(window, 'gw-control-label')).toBe('Claude has control. Tap to take back');
  const strips = () => electronApp.evaluate(() => (globalThis as any).__gwAgentBox.shown());
  await expect.poll(strips, { message: 'main laid the strips over the live view' }).toEqual({ strips: 4, topmost: true });
  expect((await agent.call('look', { session })).control).toEqual({ state: 'taken', name: 'Claude' });

  // One agent holds a screen at a time.
  await expect(agentOf(window, home).call('take', { session, name: 'Other' })).rejects.toThrow(/Claude holds this screen/);

  await agent.call('release', { session, lease });
  await expect.poll(() => shown(window, 'gw-control-box')).toBe(false);
  await expect.poll(strips).toEqual({ strips: 0, topmost: true });
});

test('Deny refuses the agent and nothing is shown', async ({ gw, window, home }) => {
  const agent = agentOf(window, home);
  await gw.waitIdle();
  const session = await agent.session();
  const { take } = await asked(window, agent, session);
  await press(window, 'gw-control-deny');
  expect(await take).toMatch(/refused: .*denied/);
  await expect.poll(() => shown(window, 'gw-control-ask')).toBe(false);
  await expect.poll(() => shown(window, 'gw-control-box')).toBe(false);
});

test('Esc, a click and a key of the user each take the screen back, and the click still acts', async ({ gw, window, home }) => {
  const agent = agentOf(window, home);
  await gw.enterSource('home');
  const p = await gw.focused();
  const cx = Math.round(p.cx);
  const cy = Math.round(p.cy);
  await gw.openMenu();
  await gw.dragCreate('door', cx, cy);
  await gw.waitIdle();
  const session = await agent.session();
  const gone = async (lease: string) => {
    await expect.poll(() => shown(window, 'gw-control-box')).toBe(false);
    await expect(agent.call('release', { session, lease })).rejects.toThrow(/not handed/);
  };

  let lease = await held(window, agent, session);
  await window.keyboard.press('Escape');
  await gone(lease);

  lease = await held(window, agent, session);
  await window.keyboard.press('a');
  await gone(lease);

  // The click that takes the screen back descends through the door, as a
  // click on a door does.
  lease = await held(window, agent, session);
  await gw.descendCell(cx, cy);
  await gone(lease);
  await expect.poll(async () => (await gw.focused()).placeDepth).toBe(p.placeDepth + 1);
});

test('closing the screen ends the take', async ({ gw, window, home }) => {
  const agent = agentOf(window, home);
  await gw.waitIdle();
  const session = await agent.session();
  const lease = await held(window, agent, session);
  await window.reload();
  await window.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
  await expect(agent.call('release', { session, lease })).rejects.toThrow(/not handed/);
  await expect.poll(() => shown(window, 'gw-control-box')).toBe(false);
});
