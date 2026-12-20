import { test } from 'node:test';
import assert from 'node:assert/strict';
import { keyEvents, keyRefusal, pointerEvent, pointerRefusal, type AgentPointerArgs, type AgentView } from './agentinput';

const BOUNDS = { x: 100, y: 50, width: 400, height: 300 };
const view = (v: Partial<AgentView> = {}): AgentView => ({ bounds: BOUNDS, hidden: false, held: 0, keyboard: true, ...v });
const step = (a: Partial<AgentPointerArgs>): AgentPointerArgs => ({ paneId: 'p1', kind: 'down', x: 150, y: 100, button: 0, buttons: 1, modifiers: [], ...a });

test('a press or a wheel begins only on a live page on screen; a move or a release needs the press held', () => {
  assert.equal(pointerRefusal(step({}), view()), '');
  assert.match(pointerRefusal(step({}), undefined), /shows no live page/, 'a pane with no view, the root among them');
  assert.match(pointerRefusal(step({}), view({ hidden: true })), /parked/);
  assert.match(pointerRefusal(step({ x: 99 }), view()), /not on the page/);
  assert.match(pointerRefusal(step({ kind: 'wheel', y: 400 }), view()), /not on the page/);
  assert.match(pointerRefusal(step({ kind: 'move' }), view()), /no press of the agent's/);
  // Held, a move goes wherever the pointer is, off the page or parked, as a
  // hand's drag stays the view's.
  assert.equal(pointerRefusal(step({ kind: 'move', x: 0, y: 0 }), view({ held: 1, hidden: true })), '');
  assert.equal(pointerRefusal(step({ kind: 'up', x: 0, y: 0, buttons: 0 }), view({ held: 1 })), '');
});

test("a step is the view's input event at the view's own point, the screen's beside it", () => {
  const origin = { x: 10, y: 20 };
  assert.deepEqual(pointerEvent(step({ button: 2, buttons: 2, modifiers: ['ctrl'] }), BOUNDS, origin), {
    type: 'mouseDown', x: 50, y: 50, globalX: 160, globalY: 120, button: 'right', clickCount: 1, modifiers: ['control'],
  });
  assert.deepEqual(pointerEvent(step({ kind: 'move', x: 600, buttons: 2 }), BOUNDS, origin), {
    type: 'mouseMove', x: 500, y: 50, globalX: 610, globalY: 120, modifiers: ['rightbuttondown'],
  });
  assert.deepEqual(pointerEvent(step({ kind: 'cancel', buttons: 0 }), BOUNDS, origin), {
    type: 'mouseUp', x: 50, y: 50, globalX: 160, globalY: 120, button: 'left', clickCount: 1, modifiers: [],
  });
  // The DOM's dy below zero scrolls up; Chromium's delta is the content's.
  const wheel = pointerEvent(step({ kind: 'wheel', dx: 0, dy: 120 }), BOUNDS, origin);
  assert.equal((wheel as { deltaY: number }).deltaY, -120);
});

test('keys go only to a live page on screen that holds the keyboard', () => {
  assert.equal(keyRefusal('p1', view()), '');
  assert.match(keyRefusal('p1', undefined), /shows no live page/);
  assert.match(keyRefusal('p1', view({ hidden: true })), /parked/);
  assert.match(keyRefusal('p1', view({ keyboard: false })), /does not hold the keyboard/);
});

test('a key is its press, the text it types, and its release', () => {
  assert.deepEqual(keyEvents({ key: 'a', modifiers: [], typed: 'a' }), [
    { type: 'keyDown', keyCode: 'a', modifiers: [] },
    { type: 'char', keyCode: 'a', modifiers: [] },
    { type: 'keyUp', keyCode: 'a', modifiers: [] },
  ]);
  assert.deepEqual(keyEvents({ key: 'Enter', modifiers: [], typed: '' }).map((e) => [e.type, e.keyCode]), [
    ['keyDown', 'Enter'],
    ['char', '\r'],
    ['keyUp', 'Enter'],
  ]);
  assert.deepEqual(keyEvents({ key: 'ArrowLeft', modifiers: ['shift'], typed: '' }).map((e) => [e.type, e.keyCode, e.modifiers]), [
    ['keyDown', 'Left', ['shift']],
    ['keyUp', 'Left', ['shift']],
  ]);
  assert.deepEqual(keyEvents({ key: 'a', modifiers: ['ctrl'], typed: '' }).map((e) => e.type), ['keyDown', 'keyUp'], 'a chord types nothing');
});
