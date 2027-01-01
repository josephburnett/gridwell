import type { ElectronApplication, Page } from '@playwright/test';
import { getGrid, getTileContent, GridSnapshot } from './oracle';

// GridwellDriver is the gesture layer the e2e tests are written against. It
// reads window.__gridwellTest, the renderer's read-only hook under ?e2e=1, for
// where to click and for the idle() settle signal, so a spec waits on state
// rather than on sleeps, and the server oracle (getGrid) for what a gesture
// created. Every click goes through window.mouse, which dispatches real CDP
// input the canvas listeners receive as they would a user's mouse.

export interface PaneInfo {
  id: string;
  x: number;
  y: number;
  w: number;
  h: number;
  focused: boolean;
  gridID: string;
  anchor: string;
  path: string[];
  textFocus: string;
  // The pane's grid is served from cache: the source serving it is dark. The
  // client derives it (client/cache.SourceDark).
  cached?: boolean;
  textMode: string;
  cx: number;
  cy: number;
  zoom: number;
  // How many doors deep the pane's place stack is; 0 is its root grid.
  // There is one stack, so a leaked frame has nowhere to hide.
  placeDepth: number;
  // The ids of the tiles this pane renders, which is its cache contents. A tile
  // the getGrid oracle sees but this does not has disappeared from the client.
  tileIds: string[];
  // The grid's selection as the client's cache holds it.
  selection: string[];
}

// The waits client/cadence declares, in ms.
export interface Cadences {
  textSaveMs: number;
  urlAddressMs: number;
  urlUpdateMs: number;
  framingSaveMs: number;
  workspaceSaveMs: number;
  shellMirrorMs: number;
  previewNeededMs: number;
  healthSettleMs: number;
  traceFadeMs: number;
  snapBackMs: number;
}

export interface MenuItem {
  index: number;
  // Door swatches sit in the top row, one per declared door. A click
  // descends into it, a drag drops a link to it. isSwatch tells them from
  // the primitives.
  isSwatch: boolean;
  // strip is an item above the primitives: the copy swatch, a template or a
  // door swatch, in that order.
  strip: boolean;
  copySwatch?: boolean;
  template?: string; // a template's row id
  templateKind?: string;
  // A template's slot on the templates grid (rpc.TemplateSlot), and while a
  // drag hovers the strip the slot it is drawn in, where the release would
  // leave it; its rect is then that slot's.
  slot?: number;
  shownSlot?: number;
  kind: string; // a primitive's; a strip item has none
  connection?: boolean; // a door swatch's: the row is a connection
  label?: string;
  uuid?: string;
  rootGridID?: string;
  status?: string;
  // The same selector the bar's crumb for this row's root grid wears, so a
  // spec can pin that the two agree.
  glyph?: string;
  // The declared grid this swatch came from, such as the home's "trash".
  // Empty on a row's own place.
  sourceGrid?: string;
  x: number;
  y: number;
  w: number;
  h: number;
}

// One roster row as the client knows it, from the position-free
// window.__gridwellTest.sources(), available wherever the focused pane sits.
export interface SourceDescriptor {
  index: number;
  connection: boolean;
  label: string;
  uuid: string;
  // The row's own grid. The files name none of their own, so this is empty
  // for that row and its roots are in sourceGrids.
  rootGridID: string;
  sourceGrids: SourceGrid[];
  // The scratch grid stamped on rootGridID, where ephemeral visits from it
  // land: empty until that grid is cached, so read it through scratchGridID().
  scratchGridID: string;
  infoError: string;
  // The row's sourcehealth class; "" for the files' row, which has none
  // because it is not a place.
  status: string;
  // The handshake's persisted view of that grid, all 0 (absent) when never
  // visited. The server-side oracle for a root-grid reframe.
  rootViewCx: number;
  rootViewCy: number;
  rootViewZoom: number;
}

// One declared grid: a grid the row is a door onto. label is grid and row
// joined (door.GridName), as "code (files)".
export interface SourceGrid {
  id: string;
  label: string;
  gridID: string;
  viewCx: number;
  viewCy: number;
  viewZoom: number;
}

// The swatches' chevron strip. chevron is "up" collapsed, "down"
// expanded, "none" when there is no control.
export interface MenuToggle {
  present: boolean;
  chevron: string;
  expanded: boolean;
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface MenuInfo {
  open: boolean;
  plusX: number;
  plusY: number;
  items: MenuItem[];
  // The hovered swatch index, or -1, read off client/menu, which owns the
  // menu's live state.
  hover: number;
  toggle: MenuToggle;
  // The strip's visible band and its scroll in px.
  strip: { x: number; y: number; w: number; h: number; scroll: number };
  // The templates' grid and each of its cells by slot, as
  // menu.Layout.SlotAt hit-tests them; w 0 with no strip.
  templates: { x: number; y: number; w: number; h: number; slots: { slot: number; x: number; y: number; w: number; h: number }[] };
}

export class GridwellDriver {
  constructor(
    private win: Page,
    public readonly origin: string,
  ) {}

  // ── Introspection (read-only hook) ──────────────────────────────────────

  panes(): Promise<PaneInfo[]> {
    return this.win.evaluate(() => (window as any).__gridwellTest.panes());
  }

  async focused(): Promise<PaneInfo> {
    const ps = await this.panes();
    const f = ps.find((p) => p.focused);
    if (!f) throw new Error('no focused pane');
    return f;
  }

  // The client's named waits, in ms, straight off client/cadence. A spec
  // derives its own waits from these, so a retuned cadence retunes the spec
  // with it and a spec can never sleep less than the debounce it waits on.
  cadences(): Promise<Cadences> {
    return this.win.evaluate(() => (window as any).__gridwellTest.cadences());
  }

  // How many mirror passes the live-shell snapshotter has taken since boot.
  shellMirrors(): Promise<number> {
    return this.win.evaluate(() => (window as any).__gridwellTest.shellMirrors());
  }

  shellEncodes(): Promise<number> {
    return this.win.evaluate(() => (window as any).__gridwellTest.shellEncodes());
  }

  // Those of shellEncodes taken on the page's main thread: a park, a close.
  shellSyncEncodes(): Promise<number> {
    return this.win.evaluate(() => (window as any).__gridwellTest.shellSyncEncodes());
  }

  // Waits for Handshake to land.
  async sources(): Promise<SourceDescriptor[]> {
    await this.win.waitForFunction(() => (window as any).__gridwellTest.sources().length > 0, null, {
      timeout: 15_000,
    });
    return this.win.evaluate(() => (window as any).__gridwellTest.sources());
  }

  // The pane ids holding per-pane client state (a.locals). A collapsed pane's
  // id must disappear here, which is the proof forgetPane ran.
  localPaneIds(): Promise<string[]> {
    return this.win.evaluate(() => (window as any).__gridwellTest.localPaneIds());
  }

  // Host callbacks the shim armed since boot and those still unfired; see
  // client/wasm's oneShot.
  oneShots(): Promise<{ armed: number; live: number; draws: number }> {
    return this.win.evaluate(() => (window as any).__gridwellTest.oneShots());
  }

  // Left-drags the divider hard to the left edge, crushing the left pane below
  // the close threshold so the release collapses it.
  async collapseLeftPane(): Promise<void> {
    const [left] = (await this.panes()).slice().sort((a, b) => a.x - b.x);
    const y = left.y + left.h / 2;
    await this.leftDragScreen(left.x + left.w - 2, y, left.x + 6, y);
  }

  menu(): Promise<MenuInfo> {
    return this.win.evaluate(() => (window as any).__gridwellTest.menu());
  }

  // Which palette the client is wearing, client/theme's own spelling. It is a
  // view preference and never a server fact, so the hook is its only oracle.
  theme(): Promise<string> {
    return this.win.evaluate(() => (window as any).__gridwellTest.theme());
  }

  // The bar circle's center: the + menu toggle on a grid, and the one place
  // the circle's right-click menu opens from.
  async circleCenter(): Promise<{ x: number; y: number }> {
    const bar = await this.bar();
    return { x: bar.left + bar.width - 24, y: bar.top + bar.height / 2 };
  }

  // Right-clicks the circle, which pops whatever circlemenu.For says that
  // slot offers.
  async rightClickCircle(): Promise<void> {
    const c = await this.circleCenter();
    await this.win.mouse.click(c.x, c.y, { button: 'right' });
  }

  // The one bar's drawn rectangle plus every segment's rect and identity. It
  // rides whichever pane has focus: left and width are that pane's span, top
  // the reserved full-width row it sits in.
  async bar(): Promise<{
    top: number;
    left: number;
    width: number;
    height: number;
    segments: Array<{
      kind: string;
      x: number;
      w: number;
      index: number;
      level: number;
      anchor?: string;
      tileID?: string;
      glyph?: string;
      closeOnly?: boolean;
      selected?: boolean;
    }>;
    // The file information button's circle, on a descent that offers it.
    beside?: { kind: string; x: number; y: number; r: number };
  }> {
    return this.win.evaluate(() => (window as any).__gridwellTest.bar());
  }

  // The bar circle's mode by barslot's name: texttoggle on a text with two modes.
  barSlot(): Promise<string> {
    return this.win.evaluate(() => (window as any).__gridwellTest.barSlot());
  }

  async barName(): Promise<{
    x: number;
    w: number;
    top: number;
    height: number;
    label: string;
    editable: boolean;
    muted: boolean;
  }> {
    const bar = await this.win.evaluate(() => (window as any).__gridwellTest.bar());
    if (!bar.title) {
      throw new Error('bar has no current-pane title (boot-blank pane?)');
    }
    const t = bar.title;
    return { x: t.x, w: t.w, top: bar.top, height: bar.height, label: t.label, editable: t.editable, muted: t.muted };
  }

  // Left toggles the tmux-style pane zoom; right opens the rename input.
  async clickBarName(button: 'left' | 'right' = 'left'): Promise<void> {
    const b = await this.barName();
    await this.win.mouse.click(b.x + b.w / 2, b.top + b.height / 2, { button });
  }

  // Exits down to workspace stack level toLevel; 0 is the session. A crumb
  // click goes to that crumb, so leaving means clicking the outer chain's tail.
  async leaveWorkspace(toLevel = 0): Promise<void> {
    const bar = await this.win.evaluate(() => (window as any).__gridwellTest.bar());
    const boundary = bar.segments.findIndex(
      (s: any) => s.kind === 'workspace' && s.level === toLevel + 1,
    );
    if (boundary <= 0) throw new Error(`no crumb before the level-${toLevel + 1} boundary`);
    const seg = bar.segments[boundary - 1];
    await this.win.mouse.click(seg.x + seg.w / 2, bar.top + bar.height / 2);
    await this.waitIdle();
  }

  // Refuses a point outside the pane's rect, which is a spec bug: the cell is
  // not where the viewport shows at this zoom. CDP silently drops events
  // outside the window, so half a gesture fires and waitIdle hangs with no clue.
  async cellCenter(paneID: string, cx: number, cy: number): Promise<{ x: number; y: number }> {
    const pt = await this.win.evaluate(
      ([id, x, y]) => (window as any).__gridwellTest.cellCenter(id, x, y),
      [paneID, cx, cy] as [string, number, number],
    );
    const panes = await this.panes();
    const p = panes.find((pn) => pn.id === paneID);
    if (p && (pt.x < p.x || pt.x >= p.x + p.w || pt.y < p.y || pt.y >= p.y + p.h)) {
      throw new Error(
        `cellCenter(${cx},${cy}) = (${pt.x},${pt.y}) lies outside pane ${paneID} ` +
          `(${p.x},${p.y} ${p.w}x${p.h}) — pick a cell inside the current viewport`,
      );
    }
    return pt;
  }

  // Waits until a press on the cell would hit tileID. waitIdle and the getGrid
  // oracle can both settle before a create's echo reaches the client's cache.
  async waitClientTileAt(paneID: string, cx: number, cy: number, tileID: string): Promise<void> {
    await this.win.waitForFunction(
      ([id, x, y, want]) => (window as any).__gridwellTest.tileAt(id, x, y) === want,
      [paneID, cx, cy, tileID] as [string, number, number, string],
      { timeout: 15_000 },
    );
  }

  // Counts the GetGrid calls this client makes from now on, per grid id, so a
  // spec can require that a write's own answer and event reconciled the view
  // with no listing read behind them.
  async watchGridReads(): Promise<{ of: (gridID: string) => number; stop: () => Promise<void> }> {
    const bodies: string[] = [];
    const pattern = '**/gridwell.v1.Gridwell/GetGrid';
    await this.win.route(pattern, async (r) => {
      bodies.push(r.request().postData() ?? '');
      await r.continue();
    });
    return {
      of: (gridID) => bodies.filter((b) => b.includes(gridID)).length,
      stop: () => this.win.unroute(pattern),
    };
  }

  // Blocks until the renderer reports no transition, drag or in-flight fetch.
  // window.mouse dispatches synchronously into the wasm handlers, so by the
  // time mouse.up() resolves the handler has armed whatever this waits on.
  async waitIdle(timeout = 20_000): Promise<void> {
    await this.win.waitForFunction(() => (window as any).__gridwellTest.idle(), null, { timeout });
  }

  // Sets the window's content to w x h and returns once the client has laid
  // its canvas out at that size (its resize handler sizes the canvas). The
  // main process answers setContentSize before the renderer sees the new
  // size, so a geometry read right after it can be of the old layout, and
  // idle cannot know of a size it has not been sent.
  async resizeWindow(app: ElectronApplication, w: number, h: number): Promise<void> {
    await app.evaluate(({ BaseWindow }, [cw, ch]) => BaseWindow.getAllWindows()[0].setContentSize(cw, ch), [w, h]);
    await this.win.waitForFunction(([cw, ch]) => {
      const c = document.querySelector('canvas');
      return c?.style.width === `${cw}px` && c?.style.height === `${ch}px`;
    }, [w, h]);
    await this.waitIdle();
  }

  // ── Gestures ────────────────────────────────────────────────────────────

  // The grid a swatch opens, matched by the swatch's label: a row's own
  // ("home", a connection's) or a declared grid's ("code (files)").
  async swatchGridID(match: string): Promise<string> {
    const rows = await this.sources();
    const gridID =
      rows.find((p) => p.label === match && p.rootGridID)?.rootGridID ??
      rows.flatMap((p) => p.sourceGrids).find((g) => g.label === match)?.gridID;
    if (!gridID) {
      throw new Error(`no swatch matching ${match}; have ${rows.flatMap((p) => [p.label, ...p.sourceGrids.map((g) => g.label)])}`);
    }
    return gridID;
  }

  // Puts the focused pane at a swatch's grid (swatchGridID).
  async enterSource(match: string): Promise<void> {
    const gridID = await this.swatchGridID(match);
    if ((await this.focused()).gridID === gridID) return; // already there
    await this.clickSwatch(match);
  }

  // The scratch grid of a row's root grid, once the client has that grid.
  async scratchGridID(match: string): Promise<string> {
    await this.win.waitForFunction(
      (m: string) =>
        ((window as any).__gridwellTest.sources() as SourceDescriptor[]).some(
          (p) => p.label === m && p.scratchGridID !== '',
        ),
      match,
      { timeout: 15_000 },
    );
    const rows = await this.sources();
    return rows.find((p) => p.label === match)!.scratchGridID;
  }

  // Clicks the focused pane's + button. It no-ops when the menu is already
  // open, since + is a toggle and a second open must not close it.
  // settled false is for a spec that holds the menu's own read open.
  async openMenu(settled = true): Promise<void> {
    const menu = await this.menu();
    if (menu.open) return;
    await this.win.mouse.click(menu.plusX, menu.plusY);
    await this.win.waitForFunction(() => (window as any).__gridwellTest.menu().open, null, {
      timeout: 5_000,
    });
    // A far node's primitives move once its policy lands, so an item's point
    // is read after the menu's own read.
    if (settled) await this.waitIdle();
  }

  // Clicks the chevron strip, the gesture every swatch sits behind because a
  // menu opens folded. It no-ops when the section is already
  // shown, so a caller never has to ask which state it is in.
  async expandSources(): Promise<void> {
    // A remote pane's menu waits on the far node's roster, so wait rather
    // than read a menu that has not been told yet.
    await this.win.waitForFunction(
      () => {
        const p = (window as any).__gridwellTest.menu();
        return p.open && p.toggle && (p.toggle.expanded || p.toggle.present);
      },
      null,
      { timeout: 15_000 },
    );
    const menu = await this.menu();
    if (menu.toggle.expanded) return;
    const t = menu.toggle;
    await this.win.mouse.click(t.x + t.w / 2, t.y + t.h / 2);
    await this.win.waitForFunction(
      () => (window as any).__gridwellTest.menu().toggle.expanded,
      null,
      { timeout: 5_000 },
    );
  }

  // Left-clicks the pane where the click lands on nothing. A click lands on
  // what it hits in any pane, so on a grid that is the empty cell nearest the
  // center; a content descent takes the click at its center.
  async focusPane(p: PaneInfo): Promise<void> {
    const pt = await this.emptyPointIn(p);
    await this.win.mouse.click(pt.x, pt.y);
    await this.waitIdle();
  }

  private async emptyPointIn(p: PaneInfo): Promise<{ x: number; y: number }> {
    const center = { x: p.x + p.w / 2, y: p.y + p.h / 2 };
    if (p.textFocus !== '') return center;
    const tiles = (await getGrid(this.origin, p.gridID)).tiles ?? [];
    const covered = (cx: number, cy: number) =>
      tiles.some((t) => {
        const [x, y, w, h] = [Number(t.x ?? 0), Number(t.y ?? 0), Number(t.w ?? 1), Number(t.h ?? 1)];
        return cx >= x && cx < x + w && cy >= y && cy < y + h;
      });
    const margin = 24; // clear of the divider grab band
    const ox = Math.floor(p.cx);
    const oy = Math.floor(p.cy);
    for (let r = 0; r <= 6; r++) {
      for (let dy = -r; dy <= r; dy++) {
        for (let dx = -r; dx <= r; dx++) {
          if (Math.max(Math.abs(dx), Math.abs(dy)) !== r || covered(ox + dx, oy + dy)) continue;
          const pt = await this.win.evaluate(
            ([id, x, y]) => (window as any).__gridwellTest.cellCenter(id, x, y),
            [p.id, ox + dx, oy + dy] as [string, number, number],
          );
          if (pt.x >= p.x + margin && pt.x < p.x + p.w - margin && pt.y >= p.y + margin && pt.y < p.y + p.h - margin) {
            return pt;
          }
        }
      }
    }
    return center;
  }

  // Drags a primitive swatch ("door", "markdown", "url", "shell") onto a cell
  // of the focused pane.
  // released runs between the release and the wait for idle, while the
  // create is still unanswered.
  async dragCreate(kind: string, cx: number, cy: number, released?: () => Promise<void>): Promise<void> {
    const menu = await this.menu();
    const item = menu.items.find((i) => !i.isSwatch && i.kind === kind);
    if (!item) throw new Error(`no menu primitive ${kind}; have ${menu.items.map((i) => i.kind)}`);
    await this.dragSwatchToCell(item, cx, cy, released);
  }

  // Drops a link, where clickSwatch descends.
  async dragSourceLink(match: string, cx: number, cy: number): Promise<void> {
    await this.expandSources();
    const menu = await this.menu();
    const item = menu.items.find((i) => i.isSwatch && i.label === match);
    if (!item) throw new Error(`no swatch ${match}; have ${menu.items.map((i) => i.label)}`);
    await this.dragSwatchToCell(item, cx, cy);
  }

  // For a drop no cell address can name, such as a point inside a pane
  // descended into a tile, where there is no grid to take a cell from.
  async dragCreateToScreen(kind: string, x: number, y: number): Promise<void> {
    const menu = await this.menu();
    const item = menu.items.find((i) => !i.isSwatch && i.kind === kind);
    if (!item) throw new Error(`no menu primitive ${kind}; have ${menu.items.map((i) => i.kind)}`);
    await this.dragSwatchToScreen(item, x, y);
  }

  private async dragSwatchToCell(item: MenuItem, cx: number, cy: number, released?: () => Promise<void>): Promise<void> {
    const f = await this.focused();
    const target = await this.cellCenter(f.id, cx, cy);
    await this.dragSwatchToScreen(item, target.x, target.y, released);
  }

  private async dragSwatchToScreen(item: MenuItem, x: number, y: number, released?: () => Promise<void>): Promise<void> {
    const sx = item.x + item.w / 2;
    const sy = item.y + item.h / 2;

    const m = this.win.mouse;
    await m.move(sx, sy);
    await m.down();
    await m.move(sx + 10, sy + 10); // past the 4px threshold: the drag arms
    await m.move(x, y, { steps: 8 });
    await m.up();
    await released?.();
    await this.waitIdle();
  }

  // A click, not a drag: on the url swatch it opens the ephemeral-visit modal,
  // where dragCreate places a tile.
  async clickMenuSwatch(kind: string): Promise<void> {
    await this.openMenu();
    const menu = await this.menu();
    const item = menu.items.find((i) => !i.isSwatch && i.kind === kind);
    if (!item) throw new Error(`no menu primitive ${kind}; have ${menu.items.map((i) => i.kind)}`);
    await this.win.mouse.click(item.x + item.w / 2, item.y + item.h / 2);
  }

  // A click, not a drag: the pane lands in the swatch's grid.
  async clickSwatch(match: string): Promise<void> {
    await this.openMenu();
    await this.expandSources();
    const menu = await this.menu();
    const item = menu.items.find((i) => i.isSwatch && i.label === match);
    if (!item) throw new Error(`no swatch ${match}; have ${menu.items.map((i) => i.label)}`);
    await this.win.mouse.click(item.x + item.w / 2, item.y + item.h / 2);
    await this.waitIdle();
  }

  // The callback xterm's link provider runs on a url click. A terminal-cell
  // link cannot be hit-tested from the canvas, so the e2e drives it here.
  async shellVisitURL(url: string): Promise<void> {
    await this.win.evaluate((u) => (window as any).__gridwellTest.shellVisitURL(u), url);
    await this.waitIdle();
  }

  // Blocks until the focused pane's terminal is attached to its PTY and tmux
  // has painted the attach. That paint CLEARS the screen, so anything written
  // into the terminal before it (shellFeed) is erased and never returns. A
  // command's own output is the proof: the PTY carries input only once
  // attached, and tmux paints before it reads. Matched on the output row, never
  // the echoed command line, which carries the marker too.
  async shellAttached(timeout = 30_000): Promise<void> {
    const marker = `gw-attached-${Math.random().toString(36).slice(2, 8)}`;
    await this.win.keyboard.type(`printf '%s\\n' ${marker}`);
    await this.win.keyboard.press('Enter');
    await this.waitShellLine(marker, timeout);
  }

  // Blocks until a row of the focused pane's terminal reads exactly line.
  async waitShellLine(line: string, timeout = 10_000): Promise<void> {
    await this.win.waitForFunction(
      (m) =>
        ((window as any).__gridwellTest.shellText() as string)
          .split('\n')
          .some((l) => l.trim() === m),
      line,
      { timeout },
    );
  }

  // Single-clicks a cell's center to descend into the tile there.
  async descendCell(cx: number, cy: number): Promise<void> {
    const f = await this.focused();
    const c = await this.cellCenter(f.id, cx, cy);
    await this.win.mouse.click(c.x, c.y);
    await this.waitIdle();
  }

  // descendCell with Control (or key) held, so the descent lands in a new pane
  // split below, which takes focus. paneId names a pane other than the focused
  // one. button 'right' with Control is the press macOS reports for a ctrl +
  // left click.
  async ctrlDescendCell(cx: number, cy: number, paneId?: string,
    key: 'Control' | 'Meta' = 'Control', button: 'left' | 'right' = 'left'): Promise<void> {
    const c = await this.cellCenter(paneId ?? (await this.focused()).id, cx, cy);
    await this.win.keyboard.down(key);
    await this.win.mouse.click(c.x, c.y, { button });
    await this.win.keyboard.up(key);
    await this.waitIdle();
  }

  // ── Tile gestures (left/right button drags over the canvas) ───────────────

  // The first move of every synthetic drag, past the 4px canvas and preload
  // threshold, so the press reads as a drag.
  private static readonly NUDGE = 8;

  // The move gesture: the tile's X and Y change on the server.
  async dragTileCell(fromCx: number, fromCy: number, toCx: number, toCy: number): Promise<void> {
    await this.dragCell(fromCx, fromCy, toCx, toCy, 'left');
  }

  // The copy gesture, a right-drag from a tile's inner third. A new
  // independent tile lands at the destination cell.
  async copyTileCell(fromCx: number, fromCy: number, toCx: number, toCy: number): Promise<void> {
    await this.dragCell(fromCx, fromCy, toCx, toCy, 'right');
  }

  // The link gesture: ctrl flips the right button from copy to link, so a
  // link lands at the destination. Ctrl is held across the press, which is
  // where the gesture classifies.
  async linkTileCell(fromCx: number, fromCy: number, toCx: number, toCy: number): Promise<void> {
    await this.dragCell(fromCx, fromCy, toCx, toCy, 'right', true);
  }

  // ctrl is held across the press, because the canvas reads the modifier off
  // the mousedown event.
  private async dragCell(fromCx: number, fromCy: number, toCx: number, toCy: number, button: 'left' | 'right', ctrl = false): Promise<void> {
    const f = await this.focused();
    const from = await this.cellCenter(f.id, fromCx, fromCy);
    const to = await this.cellCenter(f.id, toCx, toCy);
    const m = this.win.mouse;
    await m.move(from.x, from.y);
    if (ctrl) await this.win.keyboard.down('Control');
    try {
      await m.down({ button });
      await m.move(from.x + GridwellDriver.NUDGE, from.y + GridwellDriver.NUDGE);
      await m.move(to.x, to.y, { steps: 8 });
      await m.up({ button });
    } finally {
      if (ctrl) await this.win.keyboard.up('Control');
    }
    await this.waitIdle();
  }

  // A right-drag always copies. Across a source boundary a leaf copies its
  // bytes, a directory's door links, and a link tile copies as another link.
  async copyDragAcrossPanes(fromID: string, fcx: number, fcy: number, toID: string, tcx: number, tcy: number): Promise<void> {
    await this.dragAcrossPanes(fromID, fcx, fcy, toID, tcx, tcy, 'right');
  }

  // Within one node's Gridwell layer this moves the tile, home and every
  // directory alike; a file onto a Gridwell grid, or anything across a
  // connection, links.
  async leftDragAcrossPanes(fromID: string, fcx: number, fcy: number, toID: string, tcx: number, tcy: number): Promise<void> {
    await this.dragAcrossPanes(fromID, fcx, fcy, toID, tcx, tcy, 'left');
  }

  private async dragAcrossPanes(fromID: string, fcx: number, fcy: number, toID: string, tcx: number, tcy: number, button: 'left' | 'right'): Promise<void> {
    const from = await this.cellCenter(fromID, fcx, fcy);
    const to = await this.cellCenter(toID, tcx, tcy);
    const m = this.win.mouse;
    await m.move(from.x, from.y);
    await m.down({ button });
    await m.move(from.x + GridwellDriver.NUDGE, from.y + GridwellDriver.NUDGE);
    await m.move(to.x, to.y, { steps: 10 });
    await m.up({ button });
    await this.waitIdle();
  }

  // A right-drag from outside the tile's center third, so the gesture is a
  // resize rather than a copy.
  async resizeTileCell(cx: number, cy: number, toCx: number, toCy: number): Promise<void> {
    const f = await this.focused();
    // 0.35 cells past center: outside the inner-third zone of about +/-0.17.
    const center = await this.cellCenter(f.id, cx, cy);
    const next = await this.cellCenter(f.id, cx + 1, cy + 1);
    const corner = { x: center.x + 0.35 * (next.x - center.x), y: center.y + 0.35 * (next.y - center.y) };
    const to = await this.cellCenter(f.id, toCx, toCy);
    const m = this.win.mouse;
    await m.move(corner.x, corner.y);
    await m.down({ button: 'right' });
    await m.move(corner.x + GridwellDriver.NUDGE, corner.y + GridwellDriver.NUDGE);
    await m.move(to.x, to.y, { steps: 8 });
    await m.up({ button: 'right' });
    await this.waitIdle();
  }

  // Left-drags onto the focused pane's + button, which is a trashcan during a
  // drag.
  async deleteTileCell(cx: number, cy: number): Promise<void> {
    const f = await this.focused();
    const from = await this.cellCenter(f.id, cx, cy);
    const menu = await this.menu();
    const m = this.win.mouse;
    await m.move(from.x, from.y);
    await m.down({ button: 'left' });
    await m.move(from.x + GridwellDriver.NUDGE, from.y + GridwellDriver.NUDGE);
    await m.move(menu.plusX, menu.plusY, { steps: 8 });
    await m.up({ button: 'left' });
    await this.waitIdle();
  }

  // ── Pane gestures (right-drag in screen space) ────────────────────────────

  // The raw pane-gesture driver for split, swap and divider resize.
  async rightDragScreen(fromX: number, fromY: number, toX: number, toY: number): Promise<void> {
    const m = this.win.mouse;
    await m.move(fromX, fromY);
    await m.down({ button: 'right' });
    await m.move(fromX - GridwellDriver.NUDGE, fromY);
    await m.move(toX, toY, { steps: 10 });
    await m.up({ button: 'right' });
    await this.waitIdle();
  }

  // Right-drags inward from the pane's right edge band. The new pane takes
  // the far 40%, so the original, whose grid stays put (pane.StayPut), still
  // shows its centre cell.
  async splitFocusedPaneVertical(): Promise<void> {
    const p = await this.focused();
    const y = p.y + p.h / 2;
    await this.rightDragScreen(p.x + p.w - 5, y, p.x + p.w * 0.6, y);
  }

  // The cell at the middle of the new pane splitFocusedPaneVertical ('v') or
  // splitFocusedPaneHorizontal ('h') will make of the focused pane, rounded as
  // a spec rounds a pane's centre. An edge split slices the pane
  // (pane.StayPut), so a tile placed there before the split is in the new pane.
  async newPaneCell(dir: 'v' | 'h' = 'v'): Promise<[number, number]> {
    const p = await this.focused();
    const [x, y] = [Math.round(p.cx), Math.round(p.cy)];
    const cell = (await this.cellCenter(p.id, x + 1, y)).x - (await this.cellCenter(p.id, x, y)).x;
    return dir === 'v'
      ? [Math.round(p.cx + (p.w * 0.3) / cell), Math.round(p.cy)]
      : [Math.round(p.cx), Math.round(p.cy + (p.h * 0.3) / cell)];
  }

  // Right-drags inward from the pane's bottom edge band, the new pane taking
  // the bottom 40%.
  async splitFocusedPaneHorizontal(): Promise<void> {
    const p = await this.focused();
    // The one bar lives below every pane, so the whole bottom edge is the
    // pane's own border band.
    const x = p.x + p.w * 0.3;
    await this.rightDragScreen(x, p.y + p.h - 5, x, p.y + p.h * 0.6);
  }

  // The horizontal boundary between two stacked panes.
  private async hDividerGeom(): Promise<{ x: number; y: number; topPaneH: number; topId: string }> {
    const ps = (await this.panes()).slice().sort((a, b) => a.y - b.y);
    if (ps.length < 2) throw new Error('hDividerGeom needs two panes');
    const top = ps[0];
    return { x: top.x + top.w / 2, y: top.y + top.h, topPaneH: top.h, topId: top.id };
  }

  // A positive dy grows the top pane. Returns its height before and after.
  async resizeHDivider(
    button: 'left' | 'right',
    dy: number,
  ): Promise<{ before: number; after: number }> {
    const g = await this.hDividerGeom();
    // The two sides of a border are equivalent.
    if (button === 'right') {
      await this.rightDragScreen(g.x, g.y + 2, g.x, g.y + dy);
    } else {
      await this.leftDragScreen(g.x, g.y + 2, g.x, g.y + dy);
    }
    const after = (await this.panes()).find((p) => p.id === g.topId);
    return { before: g.topPaneH, after: after ? after.h : 0 };
  }

  // The clamped left-drag pane-boundary resize.
  async leftDragScreen(fromX: number, fromY: number, toX: number, toY: number): Promise<void> {
    const m = this.win.mouse;
    await m.move(fromX, fromY);
    await m.down({ button: 'left' });
    await m.move(fromX - GridwellDriver.NUDGE, fromY);
    await m.move(toX, toY, { steps: 10 });
    await m.up({ button: 'left' });
    await this.waitIdle();
  }

  // The vertical boundary between two side-by-side panes.
  private async dividerGeom(): Promise<{ x: number; y: number; leftPaneW: number; leftId: string }> {
    const ps = (await this.panes()).slice().sort((a, b) => a.x - b.x);
    if (ps.length < 2) throw new Error('dividerGeom needs two panes');
    const left = ps[0];
    return { x: left.x + left.w, y: left.y + left.h / 2, leftPaneW: left.w, leftId: left.id };
  }

  // Returns the left pane's width before and after.
  async resizeDivider(button: 'left' | 'right', dx: number): Promise<{ before: number; after: number }> {
    const g = await this.dividerGeom();
    if (button === 'right') {
      await this.rightDragScreen(g.x - 2, g.y, g.x + dx, g.y);
    } else {
      await this.leftDragScreen(g.x - 2, g.y, g.x + dx, g.y);
    }
    const after = (await this.panes()).find((p) => p.id === g.leftId);
    return { before: g.leftPaneW, after: after ? after.w : 0 };
  }

  // The bar's ascent gesture: a click on the previous chain crumb.
  async ascendViaCrumb(): Promise<void> {
    const bar = await this.win.evaluate(() => (window as any).__gridwellTest.bar());
    const depth = await this.win.evaluate(() => (window as any).__gridwellTest.workspace().depth);
    // Only the current tree's crumbs; the outer context's would cross the
    // workspace boundary.
    const chain = (bar.segments as any[]).filter((s) => s.kind === 'chain' && s.level === depth);
    if (chain.length < 2) return; // nothing to ascend to
    const seg = chain[chain.length - 2];
    await this.win.mouse.click(seg.x + seg.w / 2, bar.top + bar.height / 2);
    // The ascent animates and input is blocked until it settles.
    await this.waitIdle();
  }

  // ── View gestures ─────────────────────────────────────────────────────────

  // The universal ascend, independent of position. Prefer it over
  // middleClickCell for a bare ascent, because a computed cell center can land
  // outside the pane at high zoom and an off-pane click is swallowed.
  async middleClickPane(): Promise<void> {
    const f = await this.focused();
    await this.win.mouse.click(f.x + f.w / 2, f.y + f.h / 2, { button: 'middle' });
    await this.waitIdle();
  }

  // The universal ascend shortcut over a descended pane.
  async middleClickCell(cx: number, cy: number): Promise<void> {
    const f = await this.focused();
    const c = await this.cellCenter(f.id, cx, cy);
    await this.win.mouse.click(c.x, c.y, { button: 'middle' });
    await this.waitIdle();
  }

  // Negative dy zooms in.
  async wheelAtFocusedCenter(dy: number): Promise<void> {
    const p = await this.focused();
    await this.win.mouse.move(p.x + p.w / 2, p.y + p.h / 2);
    await this.win.mouse.wheel(0, dy);
    await this.waitIdle();
  }

  // Left-drags between empty cells, with no tile under the press point.
  async panFocusedGrid(fromCx: number, fromCy: number, toCx: number, toCy: number): Promise<void> {
    await this.dragCell(fromCx, fromCy, toCx, toCy, 'left');
  }

  // ── Oracle ──────────────────────────────────────────────────────────────

  getGrid(gridID: string): Promise<GridSnapshot> {
    return getGrid(this.origin, gridID);
  }

  getTileContent(tileID: string): Promise<string> {
    return getTileContent(this.origin, tileID);
  }

  // Types into whatever has keyboard focus. The save is debounced and idle()
  // does not cover it, so a caller that needs the bytes on the server waits on
  // getTileContent, bounded by cadences().textSaveMs.
  async typeText(s: string): Promise<void> {
    await this.win.keyboard.type(s);
    await this.waitIdle();
  }

  // Inserts s verbatim at the caret, as a paste: no key events, so no editor
  // keystroke rule (textedit.ContinueList) rewrites it. A spec that seeds a
  // body uses this; typeText is for testing what typing does.
  async pasteText(s: string): Promise<void> {
    await this.win.keyboard.insertText(s);
    await this.waitIdle();
  }


  async clickScreen(x: number, y: number): Promise<void> {
    await this.win.mouse.click(x, y);
    await this.waitIdle();
  }

  // The DOM button that flips a file descent between raw text and rendered
  // markdown, in the slot the + button occupies on a grid pane.
  async toggleTextMode(): Promise<void> {
    const menu = await this.menu();
    await this.win.mouse.click(menu.plusX, menu.plusY);
    await this.waitIdle();
  }


  // The textarea overlay's binding, or null when no pane is in raw-text mode.
  // Specs assert it covers exactly one pane, never a preview in another.
  textareaInfo(): Promise<{ paneID: string; tileID: string; hasContent: boolean; x: number; y: number; w: number; h: number } | null> {
    return this.win.evaluate(() => (window as any).__gridwellTest.textareaInfo());
  }

  // The raw-text overlay's buffer, which is what the user sees, or null.
  textareaValue(): Promise<string | null> {
    return this.win.evaluate(() => {
      const ta = document.querySelector<HTMLTextAreaElement>('#gw-text-editor');
      return ta ? ta.value : null;
    });
  }
}
