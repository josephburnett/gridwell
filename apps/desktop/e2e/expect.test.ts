import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as fs from 'node:fs';
import * as path from 'node:path';

const DESKTOP = path.resolve(__dirname, '..');

// expect.ts holds the poll steps only for a file that takes expect from it.
test("no e2e file takes expect from Playwright's module but expect.ts", () => {
  const direct = ['e2e', 'e2e-web']
    .flatMap((d) => fs.readdirSync(path.join(DESKTOP, d)).filter((f) => f.endsWith('.ts')).map((f) => path.join(d, f)))
    .filter((f) => f !== path.join('e2e', 'expect.ts'))
    .filter((f) => /import \{[^}]*\bexpect\b[^}]*\} from '@playwright\/test'|export \{ expect \} from '@playwright\/test'/.test(fs.readFileSync(path.join(DESKTOP, f), 'utf8')));
  assert.deepEqual(direct, []);
});
