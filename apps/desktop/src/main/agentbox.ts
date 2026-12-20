// The orange box's edges over native url views. A live url view is a native
// view painted over the page, so the page's own box (client/wasm control.go)
// is hidden under it; main lays four thin strips as the topmost child views,
// along the window's edges, while an agent holds the screen. The page says
// when (CH.setAgentBox); main only lays them out and keeps them on top.

import { View } from 'electron';
import type { BaseWindow } from 'electron';
import type { Bounds } from './ipc';
import type { Strips } from './picture';

// AgentBoxArgs is CH.setAgentBox's payload: the box's colour, '' for none,
// and its width in CSS px.
export interface AgentBoxArgs {
  color: string;
  width: number;
}

// stripRects is the four edges of a w×h window, each thick px: top, bottom,
// left, right, the sides between the top and bottom.
function stripRects(w: number, h: number, thick: number): Bounds[] {
  const t = Math.max(1, Math.round(thick));
  const side = Math.max(0, h - 2 * t);
  return [
    { x: 0, y: 0, width: w, height: t },
    { x: 0, y: h - t, width: w, height: t },
    { x: 0, y: t, width: t, height: side },
    { x: w - t, y: t, width: t, height: side },
  ];
}

// How a strip is made, injected so agentbox.test.ts runs under node.
type NewStrip = () => View;

export class AgentBox {
  private strips: View[] = [];
  private width = 0;
  private color = '';

  constructor(
    private readonly win: BaseWindow,
    private readonly newStrip: NewStrip = () => new View(),
  ) {
    win.on('resize', () => this.layout());
  }

  // set shows the strips in color, or removes them for ''.
  set(a: AgentBoxArgs): void {
    if (this.win.isDestroyed()) return;
    this.color = a.color;
    if (!a.color) {
      for (const s of this.strips) this.win.contentView.removeChildView(s);
      this.strips = [];
      return;
    }
    if (this.strips.length === 0) this.strips = [0, 1, 2, 3].map(() => this.newStrip());
    this.width = a.width;
    for (const s of this.strips) s.setBackgroundColor(a.color);
    this.raise();
  }

  // raise puts the strips back on top, as a view added after them would
  // cover them.
  raise(): void {
    if (this.win.isDestroyed()) return;
    for (const s of this.strips) this.win.contentView.addChildView(s);
    this.layout();
  }

  // shown is how many strips stand, and whether they are the topmost views.
  shown(): { strips: number; topmost: boolean } {
    const kids = this.win.contentView.children;
    const top = kids.slice(kids.length - this.strips.length);
    return { strips: this.strips.length, topmost: this.strips.every((s) => top.includes(s)) };
  }

  // drawn is the strips standing and their colour, as a picture draws them.
  drawn(): Strips {
    if (this.win.isDestroyed() || this.strips.length === 0) return { rects: [], color: '' };
    const [w, h] = this.win.getContentSize();
    return { rects: stripRects(w, h, this.width), color: this.color };
  }

  private layout(): void {
    if (this.win.isDestroyed() || this.strips.length === 0) return;
    const [w, h] = this.win.getContentSize();
    stripRects(w, h, this.width).forEach((r, i) => this.strips[i].setBounds(r));
  }
}
