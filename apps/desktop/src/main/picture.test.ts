import { test } from 'node:test';
import assert from 'node:assert/strict';
import { compose, pxRect, rgbOf } from './picture';

type Bitmap = Parameters<typeof compose>[0];

function solid(width: number, height: number, bgra: number[]): Bitmap {
  const data = Buffer.alloc(width * height * 4);
  for (let i = 0; i < data.length; i += 4) data.set(bgra, i);
  return { width, height, data };
}

function px(b: Bitmap, x: number, y: number): number[] {
  const at = (y * b.width + x) * 4;
  return [...b.data.subarray(at, at + 4)];
}

test('a view is drawn over the root at its bounds, clipped to it, and a fill over both', () => {
  const root = solid(10, 8, [1, 1, 1, 255]);
  const view = solid(4, 4, [9, 9, 9, 255]);
  const out = compose(root, [
    { x: 8, y: 6, image: view },
    { x: 0, y: 0, w: 2, h: 1, rgb: [255, 128, 0] },
  ]);
  assert.deepEqual(px(out, 7, 7), [1, 1, 1, 255], 'the root left of the view changed');
  assert.deepEqual(px(out, 8, 6), [9, 9, 9, 255], 'the view is not at its bounds');
  assert.deepEqual(px(out, 9, 7), [9, 9, 9, 255], 'the view clipped at the root edge is not drawn');
  assert.deepEqual(px(out, 1, 0), [0, 128, 255, 255], 'a fill is not its colour in the bitmap order');
  assert.deepEqual(px(out, 2, 0), [1, 1, 1, 255], 'a fill spilled past its rect');
  assert.deepEqual(px(root, 8, 6), [1, 1, 1, 255], 'the root capture itself was drawn on');
});

test('a layer wholly off the root is nothing', () => {
  const root = solid(4, 4, [1, 1, 1, 255]);
  const out = compose(root, [{ x: -10, y: -10, image: solid(4, 4, [9, 9, 9, 255]) }, { x: 4, y: 0, w: 3, h: 3, rgb: [1, 2, 3] }]);
  assert.deepEqual(out.data, root.data);
});

test("a CSS rect is the capture's pixels at its scale, rounded outwards", () => {
  assert.deepEqual(pxRect({ x: 10, y: 20, width: 100, height: 50 }, 1), { x: 10, y: 20, width: 100, height: 50 });
  assert.deepEqual(pxRect({ x: 10.5, y: 20, width: 100, height: 50.2 }, 2), { x: 21, y: 40, width: 200, height: 101 });
  assert.deepEqual(rgbOf('#ff8000'), [255, 128, 0]);
  assert.deepEqual(rgbOf('orange'), [0, 0, 0]);
});
