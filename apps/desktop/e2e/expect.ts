import { expect as playwrightExpect } from '@playwright/test';

// Playwright's expect, with expect.poll probing on short steps: its own
// default backs off to a probe a second, so a condition that comes true just
// after one is seen up to a second late. A poll that names intervals keeps
// its own. Every spec imports expect from here, through its fixtures.
export const POLL_INTERVALS = [50, 100, 200];

const poll = playwrightExpect.poll;

export const expect: typeof playwrightExpect = new Proxy(playwrightExpect, {
  get(target, key, receiver) {
    if (key !== 'poll') return Reflect.get(target, key, receiver);
    return (probe: Parameters<typeof poll>[0], options?: Parameters<typeof poll>[1]) =>
      poll(probe, { intervals: POLL_INTERVALS, ...(typeof options === 'string' ? { message: options } : options) });
  },
});
