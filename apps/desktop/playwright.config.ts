import { defineConfig } from '@playwright/test';
import { workers } from './e2e/display';
import { PROJECTS } from './e2e/projects';

// End-to-end tests that drive the real Electron app, Go sidecar and wasm
// renderer against a fresh on-disk database. Each test launches its own Electron
// instance, node and home (see e2e/fixtures.ts), and each worker draws on its
// own X display (e2e/display.ts), so tests run in parallel; the timing
// project's run one at a time after them (e2e/projects.ts).
export default defineConfig({
  testDir: './e2e',
  // Sweep the leftovers of previous aborted runs before this one starts; a
  // hard-killed worker skips the per-test teardown.
  globalSetup: './e2e/global-setup.ts',
  // Archive failure artifacts after the run. The next run wipes test-results/ at
  // start, so without this the isolated rerun of a failing spec destroys the
  // evidence.
  globalTeardown: './e2e/global-teardown.ts',
  fullyParallel: false,
  workers: workers(),
  projects: PROJECTS,
  forbidOnly: !!process.env.CI,
  retries: 0,
  timeout: 90_000,
  expect: { timeout: 15_000 },
  // The JSON report is how a retry survives the run: with --retries the list
  // reporter prints "1 flaky" and Playwright still exits 0, so the gate reads
  // this file afterwards (scripts/flaky-report.mjs, invoked by check-e2e).
  reporter: [['list'], ['json', { outputFile: 'playwright-report/e2e.json' }]],
  use: {
    trace: 'retain-on-failure',
  },
});
