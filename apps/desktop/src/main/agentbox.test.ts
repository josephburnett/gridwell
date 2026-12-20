import { test } from 'node:test';
import assert from 'node:assert/strict';
import { AgentBox } from './agentbox';

// A window whose contentView keeps its children in order, as Electron's
// does: addChildView of a child already there moves it to the top.
function fakeWindow() {
  let resize = () => {};
  const children: any[] = [];
  const win: any = {
    isDestroyed: () => false,
    on: (ev: string, fn: () => void) => {
      if (ev === 'resize') resize = fn;
    },
    getContentSize: () => [800, 600],
    contentView: {
      children,
      addChildView(v: any) {
        const i = children.indexOf(v);
        if (i >= 0) children.splice(i, 1);
        children.push(v);
      },
      removeChildView(v: any) {
        children.splice(children.indexOf(v), 1);
      },
    },
  };
  return { win, children, resize: () => resize() };
}

const strip = () => ({ bg: '', bounds: null as any, setBackgroundColor(c: string) { this.bg = c; }, setBounds(b: any) { this.bounds = b; } });

test('the strips stand in the colour while held, stay on top of a view added later, and go', () => {
  const { win, children } = fakeWindow();
  const box = new AgentBox(win, strip as any);
  box.set({ color: '#ff8c1a', width: 4 });
  assert.deepEqual(box.shown(), { strips: 4, topmost: true });
  assert.ok(children.every((s: any) => s.bg === '#ff8c1a'));
  // The four edges of the 800×600 window, covering nothing inside them.
  assert.deepEqual(children.map((s: any) => s.bounds), [
    { x: 0, y: 0, width: 800, height: 4 },
    { x: 0, y: 596, width: 800, height: 4 },
    { x: 0, y: 4, width: 4, height: 592 },
    { x: 796, y: 4, width: 4, height: 592 },
  ]);
  win.contentView.addChildView({ live: 'view' });
  assert.equal(box.shown().topmost, false);
  box.raise();
  assert.deepEqual(box.shown(), { strips: 4, topmost: true });
  box.set({ color: '', width: 4 });
  assert.deepEqual(box.shown(), { strips: 0, topmost: true });
  assert.equal(children.length, 1);
});

test('a picture draws the strips standing, where they stand, and none once they go', () => {
  const { win, children } = fakeWindow();
  const box = new AgentBox(win, strip as any);
  assert.deepEqual(box.drawn(), { rects: [], color: '' });
  box.set({ color: '#ff8c1a', width: 4 });
  assert.deepEqual(box.drawn(), { rects: children.map((s: any) => s.bounds), color: '#ff8c1a' });
  box.set({ color: '', width: 4 });
  assert.deepEqual(box.drawn(), { rects: [], color: '' });
});
