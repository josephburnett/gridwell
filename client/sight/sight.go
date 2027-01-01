// Package sight is what one paint drew, as an agent looking over the user's
// shoulder reads it (the MCP API's look): each pane with its place and the
// tiles drawn in it, the bar's crumbs, the notices, the + menu, the drag in
// flight, the open input, the keyboard's owner and the control state, every
// rect in the page's CSS pixels. The paint fills a Recorder from its own
// records; nothing here reads the DOM, and the e2e hooks are not its source.
package sight

import (
	"slices"
	"strings"

	"github.com/josephburnett/gridwell/client/theme"
)

// Look is the command kind that answers the sight and does nothing else.
const Look = "look"

// Capture is the command kind that asks the screen holding a tile live
// (CaptureArgs) for its preview as it shows it now: the page writes one
// capture and answers once the node has it, CaptureUnchanged when nothing
// changed since its last, or why not. It needs no take.
const Capture = "capture"

// CaptureUnchanged is a Capture's verdict when the stored preview is
// already what the screen shows.
const CaptureUnchanged = "unchanged"

// CaptureArgs is a Capture's argument: the tile, as ViewPane.live_tile_id
// names it.
type CaptureArgs struct {
	Tile string `json:"tile"`
}

// Rect is a box on screen, in CSS pixels from the page's top left.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Sight is one paint of one screen.
type Sight struct {
	Width    float64  `json:"width"`
	Height   float64  `json:"height"`
	Levels   []string `json:"levels,omitempty" jsonschema:"the workspace tiles the window is inside, outermost first"`
	Panes    []Pane   `json:"panes"`
	Bar      *Bar     `json:"bar,omitempty"`
	Notices  []Notice `json:"notices,omitempty"`
	Menu     *Menu    `json:"menu,omitempty" jsonschema:"the + menu, while open"`
	Drag     *Drag    `json:"drag,omitempty" jsonschema:"the drag in flight"`
	Input    *Input   `json:"input,omitempty" jsonschema:"the open input, the rename or the entry modal"`
	Choices  []Choice `json:"choices,omitempty" jsonschema:"the rows of the open circle menu, or the keys of the open key pad"`
	Keyboard Keyboard `json:"keyboard" jsonschema:"where typing goes"`
	Control  Control  `json:"control" jsonschema:"whether an agent may act on this screen"`
	// Unsettled is what was still in flight when an agent's command was
	// answered without the page settling (Busy.Words).
	Unsettled []string `json:"unsettled,omitempty" jsonschema:"what the page still had in flight when it answered"`
}

// Pane is one pane as drawn.
type Pane struct {
	ID      string   `json:"id"`
	Rect    Rect     `json:"rect"`
	Focused bool     `json:"focused,omitempty"`
	Anchor  string   `json:"anchor"`
	Path    []string `json:"path,omitempty" jsonschema:"the doors from the anchor down to the pane's grid"`
	Grid    string   `json:"grid,omitempty"`
	Content string   `json:"content,omitempty" jsonschema:"the content tile the pane is descended into"`
	Mode    string   `json:"mode,omitempty" jsonschema:"a text's mode: rendered, raw, info or hex"`
	Cells   *Cells   `json:"cells,omitempty" jsonschema:"where the pane's grid is drawn"`
	Live    *Live    `json:"live,omitempty" jsonschema:"the live page or terminal drawn over the pane"`
	Dark    bool     `json:"dark,omitempty" jsonschema:"the content tile's content is drawn as the dark mark, a cloud struck through: nothing here holds it and its source is dark or disabled"`
	Tiles   []Tile   `json:"tiles"`
}

// Live is a live surface over a pane's content box: a url tile's page or a
// shell's terminal. A parked one is off the screen, and the canvas draws the
// tile's preview where it sat.
type Live struct {
	Kind   string `json:"kind" jsonschema:"page or terminal"`
	Rect   Rect   `json:"rect"`
	Parked bool   `json:"parked,omitempty" jsonschema:"moved off the screen while a gesture or a menu needs the canvas there"`
}

// The kinds of Live.
const (
	LivePage     = "page"
	LiveTerminal = "terminal"
)

// Cells is where a pane's grid is drawn: the screen point of cell (0, 0)'s
// top left, and one cell's size.
type Cells struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Size float64 `json:"size"`
}

// Tile is one tile drawn on a pane's grid.
type Tile struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name,omitempty"`
	X        int64  `json:"x" jsonschema:"the cell its top left sits on"`
	Y        int64  `json:"y"`
	Rect     Rect   `json:"rect"`
	Family   string `json:"family" jsonschema:"its colour family: grid, text, url, url-live, shell, directory, workspace, ephemeral or muted"`
	Selected bool   `json:"selected,omitempty" jsonschema:"in its grid's selection, the yellow border"`
	Focused  bool   `json:"focused,omitempty" jsonschema:"the pane's focused tile, a plain click's target"`
	Link     bool   `json:"link,omitempty" jsonschema:"drawn dashed"`
	Dead     bool   `json:"dead,omitempty"`
	Dark     bool   `json:"dark,omitempty" jsonschema:"its content is drawn as the dark mark: nothing here holds it and its source is dark or disabled"`
}

// Bar is the bottom bar riding the focused pane.
type Bar struct {
	Rect   Rect    `json:"rect"`
	Crumbs []Crumb `json:"crumbs"`
	Title  *Title  `json:"title,omitempty"`
	Circle *Rect   `json:"circle,omitempty" jsonschema:"the circle at the bar's right end: the +, the trashcan or the text toggle"`
	Beside *Beside `json:"beside,omitempty" jsonschema:"the button beside the circle: a file's information, or a live shell's key pad on a phone"`
}

// Beside is the button beside the bar's circle.
type Beside struct {
	Kind string `json:"kind" jsonschema:"info or keys"`
	Rect Rect   `json:"rect"`
}

// Crumb is one crumb in the bar.
type Crumb struct {
	Index     int    `json:"index"`
	Rect      Rect   `json:"rect"`
	Workspace bool   `json:"workspace,omitempty" jsonschema:"a workspace level's band"`
	Tile      string `json:"tile,omitempty" jsonschema:"the tile it stands for"`
	Name      string `json:"name,omitempty" jsonschema:"a workspace band's name"`
	Selected  bool   `json:"selected,omitempty"`
}

// Title is the bar's centred title.
type Title struct {
	Rect     Rect   `json:"rect"`
	Label    string `json:"label"`
	Editable bool   `json:"editable,omitempty" jsonschema:"a right press renames"`
}

// Notice is one row of the notices.
type Notice struct {
	Text   string  `json:"text"`
	Info   bool    `json:"info,omitempty" jsonschema:"a blue notice, information rather than a failure"`
	Rect   Rect    `json:"rect"`
	Button *Button `json:"button,omitempty"`
}

// Button is a control drawn with its label.
type Button struct {
	Label string `json:"label"`
	Rect  Rect   `json:"rect"`
}

// Menu is the open + menu.
type Menu struct {
	Pane  string     `json:"pane"`
	Plus  Rect       `json:"plus" jsonschema:"the + circle"`
	Items []MenuItem `json:"items"`
}

// MenuItem is one item of the + menu: a primitive, a template, a swatch or
// the copy swatch.
type MenuItem struct {
	Index    int    `json:"index"`
	Rect     Rect   `json:"rect"`
	Kind     string `json:"kind" jsonschema:"primitive, template, swatch or copy-swatch"`
	Label    string `json:"label,omitempty"`
	Template string `json:"template,omitempty" jsonschema:"the template tile"`
}

// Drag is the drag in flight and what its drop would do.
type Drag struct {
	Tiles   []string `json:"tiles,omitempty" jsonschema:"the rows it carries"`
	Verdict string   `json:"verdict" jsonschema:"move, copy, link, paste or refused"`
	Why     string   `json:"why,omitempty" jsonschema:"a refused drop's reason, written under the no-entry badge"`
}

// Choice is one row of the open circle menu, or one key of the open key pad.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Rect  Rect   `json:"rect"`
}

// Input is an open input and what is typed in it.
type Input struct {
	Kind  string `json:"kind" jsonschema:"rename or entry"`
	Value string `json:"value"`
	Rect  Rect   `json:"rect"`
}

// Keyboard is the keyboard's owner (gesture.Keyboard).
type Keyboard struct {
	Owner string `json:"owner" jsonschema:"canvas, input, editor, terminal or page"`
	Pane  string `json:"pane,omitempty"`
}

// Control is whether an agent may act on this screen.
type Control struct {
	State string `json:"state" jsonschema:"free, asked or taken"`
	Name  string `json:"name,omitempty" jsonschema:"the agent asking or holding it"`
}

// FamilyWord is a colour family as sight names it.
func FamilyWord(f theme.Family) string {
	return [...]string{theme.FamilyGrid: "grid", theme.FamilyText: "text", theme.FamilyURL: "url",
		theme.FamilyURLLive: "url-live", theme.FamilyShell: "shell", theme.FamilyDirectory: "directory",
		theme.FamilyWorkspace: "workspace", theme.FamilyEphemeral: "ephemeral", theme.FamilyMuted: "muted"}[f]
}

// Recorder is what the paint in progress drew and what the last one did.
// Each paint begins it, adds what it draws, and ends it; Last is read
// between paints.
type Recorder struct {
	cur, last Sight
	// dark is the tiles the paint in progress drew as the dark mark ahead of
	// their Tile record; see Dark.
	dark map[string]bool
}

// Begin starts a paint of a w×h screen, forgetting the one in progress.
func (r *Recorder) Begin(w, h float64) {
	r.cur = Sight{Width: w, Height: h, Panes: r.cur.Panes[:0], Notices: r.cur.Notices[:0], Choices: r.cur.Choices[:0]}
	clear(r.dark)
}

// Dark records the dark mark drawn: over a pane recorded, or with pane ""
// for a tile whose Tile record follows.
func (r *Recorder) Dark(pane, tile string) {
	if pane == "" {
		if r.dark == nil {
			r.dark = map[string]bool{}
		}
		r.dark[tile] = true
		return
	}
	for i := range r.cur.Panes {
		if r.cur.Panes[i].ID == pane {
			r.cur.Panes[i].Dark = true
		}
	}
}

// Pane records a pane drawn, before its tiles.
func (r *Recorder) Pane(p Pane) {
	p.Tiles = nil
	r.cur.Panes = append(r.cur.Panes, p)
}

// Tile records a tile drawn on pane's grid; one on a pane not recorded is
// not on screen.
func (r *Recorder) Tile(pane string, t Tile) {
	for i := range r.cur.Panes {
		if r.cur.Panes[i].ID == pane {
			if r.dark[t.ID] {
				t.Dark = true
				delete(r.dark, t.ID)
			}
			r.cur.Panes[i].Tiles = append(r.cur.Panes[i].Tiles, t)
			return
		}
	}
}

// Live records the live surface over a pane recorded.
func (r *Recorder) Live(pane string, l Live) {
	for i := range r.cur.Panes {
		if r.cur.Panes[i].ID == pane {
			r.cur.Panes[i].Live = &l
		}
	}
}

// Bar records the bar; Crumb adds to it.
func (r *Recorder) Bar(b Bar) { r.cur.Bar = &b }

// Crumb records one crumb of the bar recorded.
func (r *Recorder) Crumb(c Crumb) {
	if r.cur.Bar != nil {
		r.cur.Bar.Crumbs = append(r.cur.Bar.Crumbs, c)
	}
}

// Title records the bar's title.
func (r *Recorder) Title(t Title) {
	if r.cur.Bar != nil {
		r.cur.Bar.Title = &t
	}
}

// Notice records one notice row.
func (r *Recorder) Notice(n Notice) { r.cur.Notices = append(r.cur.Notices, n) }

// Circle records the bar's circle.
func (r *Recorder) Circle(c Rect) {
	if r.cur.Bar != nil {
		r.cur.Bar.Circle = &c
	}
}

// Beside records the button beside the bar's circle.
func (r *Recorder) Beside(b Beside) {
	if r.cur.Bar != nil {
		r.cur.Bar.Beside = &b
	}
}

// Choice records a Choice.
func (r *Recorder) Choice(c Choice) { r.cur.Choices = append(r.cur.Choices, c) }

// Menu records the open + menu.
func (r *Recorder) Menu(m Menu) { r.cur.Menu = &m }

// Drag records the drag in flight.
func (r *Recorder) Drag(d Drag) { r.cur.Drag = &d }

// Input records the open input.
func (r *Recorder) Input(i Input) { r.cur.Input = &i }

// State records what the paint read from the window: its levels, the
// keyboard's owner and the control state.
func (r *Recorder) State(levels []string, k Keyboard, c Control) {
	r.cur.Levels, r.cur.Keyboard, r.cur.Control = slices.Clone(levels), k, c
}

// End finishes the paint: it is now the last, panes in id order.
func (r *Recorder) End() {
	slices.SortFunc(r.cur.Panes, func(a, b Pane) int { return strings.Compare(a.ID, b.ID) })
	r.cur, r.last = r.last, r.cur
}

// Last is the last finished paint, the recorder's buffers not shared.
func (r *Recorder) Last() Sight {
	s := r.last
	s.Panes = make([]Pane, len(r.last.Panes))
	for i, p := range r.last.Panes {
		p.Tiles = append([]Tile{}, p.Tiles...)
		p.Path = slices.Clone(p.Path)
		s.Panes[i] = p
	}
	s.Notices = slices.Clone(s.Notices)
	s.Choices = slices.Clone(s.Choices)
	if b := s.Bar; b != nil {
		c := *b
		c.Crumbs = slices.Clone(b.Crumbs)
		s.Bar = &c
	}
	return s
}
