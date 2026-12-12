import { test } from 'node:test';
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import { MouseButtons } from './buttons';

// A fake osascript: each line written in is answered with the next of
// answers, in the chunks given, as the window server's buttons.
function fake(answers: string[][]) {
  const p = new EventEmitter() as any;
  const written: string[] = [];
  p.stdout = new EventEmitter();
  p.stdin = Object.assign(new EventEmitter(), {
    write: (s: string) => {
      written.push(s);
      for (const chunk of answers.shift() ?? []) queueMicrotask(() => p.stdout.emit('data', chunk));
    },
  });
  p.kill = () => p.emit('exit');
  return { p, written };
}

test('MouseButtons answers the window server\'s buttons, one ask a line', async () => {
  let started = 0;
  const f = fake([['2\n'], ['0', '\n']]);
  const b = new MouseButtons(() => (started++, f.p));
  assert.equal(await b.read(), 2);
  assert.equal(await b.read(), 0, 'a line split across reads');
  assert.equal(started, 1, 'one osascript for every ask');
  assert.equal(f.written.length, 2);
});

test('MouseButtons answers unknown, never none, once osascript cannot answer', async () => {
  const f = fake([['nonsense\n']]);
  const b = new MouseButtons(() => f.p);
  assert.equal(await b.read(), undefined, 'a line that is no button state');
  const waiting = b.read();
  f.p.emit('exit');
  assert.equal(await waiting, undefined, 'an ask in flight when it died');
  let started = 0;
  const g = new MouseButtons(() => (started++, fake([]).p));
  const asked = g.read();
  (g as any).p.stdin.emit('error');
  assert.equal(await asked, undefined);
  assert.equal(await g.read(), undefined);
  assert.equal(started, 1, 'it never asks again');
});
