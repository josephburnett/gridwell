import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { TIMED, TIME_BOUND } from './projects';

const DESKTOP = path.resolve(__dirname, '..');

function specs(): string[] {
  return ['e2e', 'e2e-web'].flatMap((d) =>
    fs.readdirSync(path.join(DESKTOP, d)).filter((f) => f.endsWith('.spec.ts')).map((f) => path.join(d, f)),
  );
}

test('a spec that bounds a time in milliseconds runs in the timing project', () => {
  const untagged = specs().filter((f) => {
    const src = fs.readFileSync(path.join(DESKTOP, f), 'utf8');
    return TIME_BOUND.test(src) && !TIMED.test(src);
  });
  assert.deepEqual(untagged, []);
});

test('the bound the check reads is the one a budget spec writes', () => {
  assert.ok(TIME_BOUND.test('expect(report.p95).toBeLessThanOrEqual(P95_BUDGET_MS);'));
  assert.ok(TIME_BOUND.test('expect(w).toBeLessThan(\n    QUIT_FLUSH_WATCHDOG_MS + 2_000,\n  );'));
  assert.ok(TIME_BOUND.test('await expect.poll(point, { timeout: SHOWN_MS, intervals: [10] }).toEqual(at);'));
  assert.ok(!TIME_BOUND.test('expect(n).toBeLessThan(64);'));
  assert.ok(!TIME_BOUND.test('await expect.poll(row, { timeout: URL_MS * 20 }).toBe(u);'));
});
