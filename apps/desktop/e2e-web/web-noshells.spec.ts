import { test as base, Page } from '@playwright/test';
import { expect } from '../e2e/expect';
import * as path from 'node:path';
import * as fs from 'node:fs';
import { seedHome } from '../e2e/fixtures';
import { removeHome } from '../e2e/homes';
import { Served, spawnServe, stopServe, freePort, authenticate } from './fixtures';
import { GridwellDriver } from '../e2e/driver';

// server.yaml `disable_shells: true`, seen from a real client: the + menu
// offers every primitive except shell. The flag rides the Handshake into caps,
// the one owner of what this client can do, and the same server refuses shell
// creates outright, so the menu gap is what a server-side refusal looks like.
// The suites without the flag, web-core.spec.ts and its neighbors and
// browser-shim.spec.ts in the Electron suite, pin the default, where the shell
// swatch is present.


type Fixtures = {
  serve: Served;
  window: Page;
  gw: GridwellDriver;
};

const test = base.extend<Fixtures>({
  serve: async ({}, use) => {
    const home = seedHome();
    fs.appendFileSync(path.join(home, 'server.yaml'), 'disable_shells: true\n');
    const served = await spawnServe(home, await freePort());
    await use(served);
    await stopServe(served.child);
    removeHome(home);
  },

  window: async ({ serve, page }, use) => {
    await authenticate(page, serve);
    await page.goto(serve.origin + '/?e2e=1');
    await page.waitForFunction(() => !!(window as any).__gridwellTest, null, { timeout: 30_000 });
    await use(page);
  },

  gw: async ({ window, serve }, use) => {
    await use(new GridwellDriver(window, serve.origin));
  },
});

test('disable_shells removes the shell primitive from the + menu', async ({ gw }) => {
  await gw.enterSource('home'); // a writable grid, so the primitives show
  await gw.openMenu();
  const menu = await gw.menu();
  const primitives = menu.items.filter((i: any) => !i.isSwatch).map((i: any) => i.kind);
  expect(primitives, 'the other primitives all survive').toEqual(
    expect.arrayContaining(['door', 'markdown', 'url', 'workspace']),
  );
  expect(primitives, 'the shell swatch must be gone').not.toContain('shell');
});

export { expect };
