// An agent's input into a live page: the pointer steps and keys the renderer
// plays for an agent holding the screen (client/sight), as the input events
// sendInputEvent takes on the page's view. webviews.ts injects them, the one
// route an agent's input takes into a page; the root's webContents holds no
// view, so no injection reaches the page's own controls.

import type { KeyboardInputEvent, MouseInputEvent, MouseWheelInputEvent } from 'electron';
import type { Bounds } from './ipc';

// CH.agentPointer's payload: one pointer step at x, y in canvas CSS px, the
// DOM button it moves and the buttons held after it, the modifiers held
// (client/sight's names), and a wheel's turn in the DOM's sign. cancel lets
// go of the agent's press in flight where it is.
export interface AgentPointerArgs {
  paneId: string;
  kind: 'down' | 'move' | 'up' | 'wheel' | 'cancel';
  x: number;
  y: number;
  button: number;
  buttons: number;
  modifiers: string[];
  dx?: number;
  dy?: number;
}

// One key as client/sight.KeyStroke carries it: the DOM key, the modifiers
// held, and the text it types, '' for none.
interface AgentKey {
  key: string;
  modifiers: string[];
  text: string;
}

// CH.agentKeys's payload: keys pressed in turn on the page in paneId.
export interface AgentKeysArgs {
  paneId: string;
  keys: AgentKey[];
}

// What the registry knows of the view an agent's input is aimed at.
export interface AgentView {
  bounds: Bounds;
  hidden: boolean;
  // The buttons the agent's press holds on it, 0 for none.
  held: number;
  // Whether the page is the keyboard's owner.
  keyboard: boolean;
}

// A modifier as an input event names it.
type Mod = NonNullable<KeyboardInputEvent['modifiers']>[number];

const BUTTONS = ['left', 'middle', 'right'] as const;
const HELD: [number, Mod][] = [
  [1, 'leftbuttondown'],
  [2, 'rightbuttondown'],
  [4, 'middlebuttondown'],
];
const MODIFIERS: Record<string, Mod> = { shift: 'shift', ctrl: 'control', alt: 'alt', meta: 'meta' };

function modsOf(names: string[]): Mod[] {
  return names.map((m) => MODIFIERS[m]).filter((m): m is Mod => !!m);
}

// pointerRefusal is why a step goes nowhere, '' where it goes to the page: a
// pane with no live page, a press or a wheel on a parked page or off it, and
// a move or a release with no press of the agent's held there.
export function pointerRefusal(a: AgentPointerArgs, v: AgentView | undefined): string {
  if (!v) return `refused: pane ${a.paneId} shows no live page`;
  const begins = a.kind === 'down' || a.kind === 'wheel';
  if (begins && v.hidden) return `refused: the page in pane ${a.paneId} is parked while the canvas needs its place`;
  const b = v.bounds;
  if (begins && (a.x < b.x || a.y < b.y || a.x >= b.x + b.width || a.y >= b.y + b.height)) {
    return `refused: ${a.x},${a.y} is not on the page in pane ${a.paneId}`;
  }
  if ((a.kind === 'move' || a.kind === 'up') && v.held === 0) return `refused: no press of the agent's is held on the page in pane ${a.paneId}`;
  return '';
}

// pointerEvent is a step as the view's input event: x, y in the view's own
// coordinates and globalX, globalY on the screen, origin the window's content
// origin, as the OS reports a hand's.
export function pointerEvent(a: AgentPointerArgs, b: Bounds, origin: { x: number; y: number }): MouseInputEvent | MouseWheelInputEvent {
  const at = { x: Math.round(a.x - b.x), y: Math.round(a.y - b.y), globalX: Math.round(origin.x + a.x), globalY: Math.round(origin.y + a.y) };
  const mods = modsOf(a.modifiers);
  const button = BUTTONS[a.button] ?? 'left';
  switch (a.kind) {
    case 'down':
      return { type: 'mouseDown', ...at, button, clickCount: 1, modifiers: mods } as MouseInputEvent;
    case 'up':
    case 'cancel':
      return { type: 'mouseUp', ...at, button, clickCount: 1, modifiers: mods } as MouseInputEvent;
    case 'wheel':
      // Chromium's wheel delta is the content's motion, the DOM's the
      // scroll's: one is the other's negative.
      return { type: 'mouseWheel', ...at, deltaX: -(a.dx ?? 0), deltaY: -(a.dy ?? 0), modifiers: mods } as MouseWheelInputEvent;
  }
  const held = HELD.filter(([bit]) => (a.buttons & bit) !== 0).map(([, m]) => m);
  return { type: 'mouseMove', ...at, modifiers: [...mods, ...held] } as MouseInputEvent;
}

// keyRefusal is why keys go nowhere, '' where they go to the page: a pane
// with no live page, a parked page, or a page that does not hold the
// keyboard.
export function keyRefusal(paneId: string, v: AgentView | undefined): string {
  if (!v) return `refused: pane ${paneId} shows no live page`;
  if (v.hidden) return `refused: the page in pane ${paneId} is parked while the canvas needs its place`;
  if (!v.keyboard) return `refused: the page in pane ${paneId} does not hold the keyboard`;
  return '';
}

// ELECTRON_KEYS is the keyCode sendInputEvent names each DOM key by that is
// not its own character.
const ELECTRON_KEYS: Record<string, string> = {
  Enter: 'Enter',
  Escape: 'Escape',
  Tab: 'Tab',
  Backspace: 'Backspace',
  Delete: 'Delete',
  ' ': 'Space',
  Home: 'Home',
  End: 'End',
  PageUp: 'PageUp',
  PageDown: 'PageDown',
  ArrowUp: 'Up',
  ArrowDown: 'Down',
  ArrowLeft: 'Left',
  ArrowRight: 'Right',
};

// keyEvents is one key as the view's input events: its press, the text it
// types where it types any (Enter's a carriage return, as a hand's is), and
// its release.
export function keyEvents(k: AgentKey): KeyboardInputEvent[] {
  const keyCode = ELECTRON_KEYS[k.key] ?? k.key;
  const modifiers = modsOf(k.modifiers);
  const out: KeyboardInputEvent[] = [{ type: 'keyDown', keyCode, modifiers }];
  const text = k.key === 'Enter' && modifiers.length === 0 ? '\r' : k.text;
  if (text) out.push({ type: 'char', keyCode: text, modifiers });
  out.push({ type: 'keyUp', keyCode, modifiers });
  return out;
}
