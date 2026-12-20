// A look's picture of the screen as the user sees it: the root page's
// capture, each live view's capture over it at its bounds, the agent box's
// strips over those, and each mask (a live terminal, client/sight.Masks)
// filled, then scaled to the size the renderer asks (sight.Fit). The
// arithmetic is pure so picture.test.ts runs it under node; webviews.ts
// captures and drawPicture encodes.

import { nativeImage } from 'electron';
import type { NativeImage } from 'electron';
import type { Bounds } from './ipc';

// CH.pictureScreen's payload: the picture's size in its own pixels, its JPEG
// quality, the rects to mask in CSS px and the mask's colour.
export interface PictureArgs {
  width: number;
  height: number;
  quality: number;
  masks: Bounds[];
  mask: string;
}

// CH.pictureScreen's answer: the JPEG, and each live view that gave no
// picture, by its pane, with why.
export interface PictureResult {
  jpegBase64: string;
  unpainted: { paneId: string; why: string }[];
}

// A bitmap as NativeImage.toBitmap answers one: four bytes a pixel, blue,
// green, red, alpha, rows top to bottom.
interface Bitmap {
  width: number;
  height: number;
  data: Buffer;
}

// One layer over the base, at x, y in the base's pixels: a bitmap, or a
// solid fill of w×h.
type Layer =
  | { x: number; y: number; image: Bitmap }
  | { x: number; y: number; w: number; h: number; rgb: [number, number, number] };

// pxRect is a rect in CSS px as the base's pixels, scale base pixels per CSS
// px, rounded outwards so a view's edge leaves no seam.
export function pxRect(b: Bounds, scale: number): Bounds {
  const x0 = Math.floor(b.x * scale);
  const y0 = Math.floor(b.y * scale);
  const x1 = Math.ceil((b.x + b.width) * scale);
  const y1 = Math.ceil((b.y + b.height) * scale);
  return { x: x0, y: y0, width: Math.max(0, x1 - x0), height: Math.max(0, y1 - y0) };
}

// rgbOf reads a #rrggbb colour, black for anything else.
export function rgbOf(color: string): [number, number, number] {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(color);
  return m ? [parseInt(m[1], 16), parseInt(m[2], 16), parseInt(m[3], 16)] : [0, 0, 0];
}

// compose is base with each layer drawn over it in order, clipped to it.
export function compose(base: Bitmap, layers: Layer[]): Bitmap {
  const out: Bitmap = { width: base.width, height: base.height, data: Buffer.from(base.data) };
  const row = base.width * 4;
  for (const l of layers) {
    const w = 'image' in l ? l.image.width : l.w;
    const h = 'image' in l ? l.image.height : l.h;
    const x0 = Math.max(0, l.x);
    const y0 = Math.max(0, l.y);
    const x1 = Math.min(base.width, l.x + w);
    const y1 = Math.min(base.height, l.y + h);
    if (x1 <= x0 || y1 <= y0) continue;
    for (let y = y0; y < y1; y++) {
      if ('image' in l) {
        const src = (y - l.y) * l.image.width * 4 + (x0 - l.x) * 4;
        l.image.data.copy(out.data, y * row + x0 * 4, src, src + (x1 - x0) * 4);
        continue;
      }
      for (let x = x0; x < x1; x++) {
        const at = y * row + x * 4;
        out.data[at] = l.rgb[2];
        out.data[at + 1] = l.rgb[1];
        out.data[at + 2] = l.rgb[0];
        out.data[at + 3] = 255;
      }
    }
  }
  return out;
}

// A capture to draw over the root's: a view's, at its bounds in CSS px.
export interface Shot {
  image: NativeImage;
  at: Bounds;
}

// The agent box's strips as AgentBox lays them, in CSS px, and their colour,
// '' while none stand.
export interface Strips {
  rects: Bounds[];
  color: string;
}

// flat is img as one bitmap at its own pixels: a capture holds one at the
// display's scale factor, whose size getSize answers in DIP.
function flat(img: NativeImage): Bitmap {
  const f = img.getScaleFactors()[0] ?? 1;
  const s = img.getSize(f);
  const data = img.toBitmap({ scaleFactor: f });
  const width = Math.max(1, Math.round(s.width * f));
  return { width, height: Math.floor(data.length / 4 / width), data };
}

// drawPicture is the root's capture, contentWidth CSS px wide, with the
// views, the strips and the masks over it, at a's size and quality, as a JPEG.
export function drawPicture(root: NativeImage, contentWidth: number, views: Shot[], strips: Strips, a: PictureArgs): string {
  const base = flat(root);
  const scale = base.width / Math.max(1, contentWidth);
  const layers: Layer[] = [];
  for (const v of views) {
    const r = pxRect(v.at, scale);
    if (r.width === 0 || r.height === 0) continue;
    const view = flat(v.image);
    const sized = nativeImage
      .createFromBitmap(view.data, { width: view.width, height: view.height })
      .resize({ width: r.width, height: r.height, quality: 'best' });
    layers.push({ x: r.x, y: r.y, image: { width: r.width, height: r.height, data: sized.toBitmap() } });
  }
  const fills: [Bounds[], string][] = [
    [strips.color ? strips.rects : [], strips.color],
    [a.masks, a.mask],
  ];
  for (const [rects, color] of fills) {
    for (const b of rects) {
      const r = pxRect(b, scale);
      layers.push({ x: r.x, y: r.y, w: r.width, h: r.height, rgb: rgbOf(color) });
    }
  }
  const out = compose(base, layers);
  return nativeImage
    .createFromBitmap(out.data, { width: out.width, height: out.height })
    .resize({ width: a.width, height: a.height, quality: 'best' })
    .toJPEG(a.quality)
    .toString('base64');
}
