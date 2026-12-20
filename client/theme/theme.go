// Package theme owns the client's colors. Two palettes, one struct, one
// default, and no other spelling of a color anywhere the client draws: canvas,
// DOM chrome, the terminal, and the rendered-document stylesheet all read a
// Palette. It is a view preference, never a fact about the user's things, so
// nothing here reaches the store or the wire.
package theme

import (
	"reflect"
	"strings"
)

// Theme names a palette.
type Theme int

const (
	Dark Theme = iota
	Light
)

// Default is what a client with no stored preference wears.
func Default() Theme { return Dark }

// All is every theme a user may pick, in menu order.
func All() []Theme { return []Theme{Dark, Light} }

// String is the theme's one spelling outside this package: the stored
// preference, the menu item's id, and the e2e hook all read it.
func (t Theme) String() string {
	if t == Light {
		return "light"
	}
	return "dark"
}

// Label is what a menu row reads.
func (t Theme) Label() string {
	if t == Light {
		return "Light mode"
	}
	return "Dark mode"
}

// Parse reads String back. An absent or unreadable preference is not something
// the user can act on, so it lands on Default and says it was not a choice.
func Parse(s string) (Theme, bool) {
	switch s {
	case "dark":
		return Dark, true
	case "light":
		return Light, true
	}
	return Default(), false
}

// Palette is every color the client draws, once. A field is a role, not a
// shade: the two palettes differ in value and never in which roles exist, so a
// drawing site cannot ask for a color one theme has and the other does not.
type Palette struct {
	// The window's ground and a text tile's reading body.
	Bg          string
	FileInnerBg string
	// Error rows read as alarm; Info rows, an expected reconciliation, take the
	// focus-blue family so they read as a note.
	ErrNoticeBg    string
	ErrNoticeText  string
	InfoNoticeBg   string
	InfoNoticeText string
	PaneBorder     string
	FocusBorder    string
	// FocusBorderFaded outlines a descended but unfocused pane.
	FocusBorderFaded string
	// DirectoryBorder is the outside colour, a dark red, a hue no kind uses: a
	// directory, its door and every file in it read as outside the system.
	DirectoryBorder      string
	DirectoryBorderFaded string
	// DirectoryFill is a file's body in a directory.
	DirectoryFill string
	// Grid lines are uniformly blue: every grid is a grid, whatever owns it.
	GridLineInterior string
	// Each kind has its own identity: text olive green, url purple.
	MarkdownFill      string
	MarkdownLine      string
	MarkdownLineFaded string
	URLFill           string
	URLLine           string
	URLLineFaded      string
	// URLLiveLine is a url tile with a native view attached; its faded
	// variant stays stronger than the frozen one, so live reads in any pane.
	URLLiveLine      string
	URLLiveLineFaded string
	// ShellBorder is its own hue: bash runs outside Gridwell's data world.
	ShellBorder      string
	ShellBorderFaded string
	// ShellFill is the body behind a shell tile's preview or glyph.
	ShellFill string
	// Workspace tiles: teal, a hue no other kind uses.
	WorkspaceFill   string
	WorkspaceBorder string
	// AgentControl is the box round the whole screen while an agent holds it.
	AgentControl string
	// EphemeralBorder overrides the kind color, because ascending sends the
	// tile to the trash, and the border is the warning.
	EphemeralBorder      string
	EphemeralBorderFaded string
	// SourceLabelBg is opaque enough that a label reads over any preview.
	SourceLabelBg string
	// NoEntry{Fill,Stroke} draw the no-entry badge on a rejected drop.
	NoEntryFill   string
	NoEntryStroke string
	Locked        string
	// FocusedTile outlines a pane's focused tile, the keyboard target a plain
	// click lands on, and the menu swatch under the cursor, outside the tile.
	FocusedTile string
	// Selection is the yellow border inside every tile of a grid's selection,
	// a hue no other role uses, so it reads beside the focused tile's gold,
	// a link's dashes and the crush red.
	Selection string
	// Trace reads stronger than the focused tile's gold, so both can show at
	// once.
	Trace   string
	EdgeDot string
	PlusBg  string
	// PlusBgHi is the + button under the cursor.
	PlusBgHi string
	// PlusBgDelete confirms that a release over the trashcan deletes.
	PlusBgDelete string
	PlusFg       string
	// NoLiveFg dims the slashed go-live glyph where caps.LiveURL is false.
	NoLiveFg      string
	MenuBg        string
	MenuItemHi    string
	Muted         string
	TileResize    string
	SwapArrow     string
	CloseWarn     string
	SplitInactive string
	// ScrimStroke casings a preview line over a tile body of any shade.
	ScrimStroke string
	// Door tints for a non-enterable row (client/sourcehealth). Broken,
	// every failure whatever the reason, takes the red alarm family; waiting
	// takes neutral grey, because nothing has gone wrong yet.
	DoorBrokenTint  string
	DoorWaitingTint string
	// A dead link (client/deadlink) is a state, not a failure, so it gets no
	// alarm color: the veil fades it and the outline and label go muted.
	DeadLinkVeil string
	DeadLink     string

	// The bar's band per pane family; the url and shell families wear their
	// kind's fill, so they have no field of their own.
	BarGridBand      string
	BarTextBand      string
	BarDirectoryBand string
	BarEphemeralBand string
	// BarInk is the bar's own lettering, over a band of any family.
	BarInk string
	// CircleRim is a casing, not lettering, so it stays lighter than the chip
	// in both palettes.
	CircleRim string
	// CrumbHere is the wide workspace tile crumb for the level you are in.
	CrumbHere string
	// CrumbIdle is a crumb that is not where you are: a workspace level you
	// are outside, and the outline of one whose row has not arrived yet.
	CrumbIdle string
	// The bar chip on a pane whose grid is served from cache.
	CachedChipBg string
	CachedChipFg string

	// TextFg is the user's own bytes wherever they are painted raw.
	TextFg      string
	ShellCursor string
	// PreviewLetterbox fills what a frozen capture's aspect ratio leaves over.
	PreviewLetterbox string

	// The rendered-document stylesheet (client/markdown), worn by both the
	// focused overlay and the rasterized preview.
	DocFg       string
	DocLink     string
	DocCodeBg   string
	DocQuoteBar string
	DocQuoteFg  string
	DocRule     string
	// Code's token colours (markdown.codeTokens), each legible on DocCodeBg.
	CodeKeyword string
	CodeString  string
	CodeComment string
	CodeNumber  string
	CodeTitle   string
	CodeType    string
	CodeAttr    string

	// DOM chrome: the url modal, the boot overlay, the circle's own menu.
	Scrim      string
	Border     string
	Surface    string
	SurfaceHi  string
	PrimaryHi  string
	Dim        string
	SubtleText string
	CardShadow string
}

// Family is a colour family: what a tile, a pane, a swatch or a crumb wears.
// client/pane classifies (pane.TileFamily, pane.FamilyOf) and Palette.Family
// is the one table from a family to its shades, so no two drawers disagree.
type Family int

const (
	FamilyGrid Family = iota // a grid of home's or a far node's, and its door
	FamilyText
	FamilyURL
	FamilyURLLive // a url tile with a live view
	FamilyShell
	FamilyDirectory // a directory, its door and every file in it
	FamilyWorkspace
	// FamilyEphemeral beats the kind's, because ascending trashes the tile.
	FamilyEphemeral
	FamilyMuted // a kind with no colour of its own
)

// FamilyColors is one family's shades: its body, its outline saturated and
// faded, and the bar's band.
type FamilyColors struct{ Fill, Line, LineFaded, Band string }

// Family is the one table from a family to its shades.
func (p Palette) Family(f Family) FamilyColors {
	switch f {
	case FamilyText:
		return FamilyColors{p.MarkdownFill, p.MarkdownLine, p.MarkdownLineFaded, p.BarTextBand}
	case FamilyURL:
		return FamilyColors{p.URLFill, p.URLLine, p.URLLineFaded, p.URLFill}
	case FamilyURLLive:
		return FamilyColors{p.URLFill, p.URLLiveLine, p.URLLiveLineFaded, p.URLFill}
	case FamilyShell:
		return FamilyColors{p.ShellFill, p.ShellBorder, p.ShellBorderFaded, p.ShellFill}
	case FamilyDirectory:
		return FamilyColors{p.DirectoryFill, p.DirectoryBorder, p.DirectoryBorderFaded, p.BarDirectoryBand}
	case FamilyWorkspace:
		return FamilyColors{p.WorkspaceFill, p.WorkspaceBorder, p.WorkspaceBorder, p.WorkspaceFill}
	case FamilyEphemeral:
		return FamilyColors{p.Locked, p.EphemeralBorder, p.EphemeralBorderFaded, p.BarEphemeralBand}
	case FamilyMuted:
		return FamilyColors{p.Locked, p.Muted, p.Muted, p.Locked}
	}
	return FamilyColors{p.Bg, p.FocusBorder, p.FocusBorderFaded, p.BarGridBand}
}

var dark = Palette{
	Bg:          "#0c0d11",
	FileInnerBg: "#1c1f26",

	ErrNoticeBg:    "#3a1216",
	ErrNoticeText:  "#ff9a9a",
	InfoNoticeBg:   "#16203a",
	InfoNoticeText: "#9ab0ff",

	PaneBorder:       "#1f2229",
	FocusBorder:      "#4a6fff",
	FocusBorderFaded: "#2c3d70",

	DirectoryBorder:      "#a83232",
	DirectoryBorderFaded: "#5a1c1c",
	DirectoryFill:        "#26100f",

	GridLineInterior: "#1c2540",

	MarkdownFill:      "#2c3a1a",
	MarkdownLine:      "#8aa05a",
	MarkdownLineFaded: "#4a5a3a",
	URLFill:           "#2b1a3a",
	URLLine:           "#7a5a9a",
	URLLineFaded:      "#4a3a5a",
	URLLiveLine:       "#a07acc",
	URLLiveLineFaded:  "#5c4478",

	ShellBorder:      "#d4863a",
	ShellBorderFaded: "#6e4a22",
	ShellFill:        "#2e220f",

	WorkspaceFill:   "#10282b",
	WorkspaceBorder: "#3aa8a8",
	AgentControl:    "#ff8c1a",

	EphemeralBorder:      "#8b8e96",
	EphemeralBorderFaded: "#4b4d52",

	SourceLabelBg: "rgba(20, 12, 8, 0.78)",
	NoEntryFill:   "#c93030",
	NoEntryStroke: "#f6f6f6",
	Locked:        "#26262a",
	FocusedTile:   "#e3b16f",
	Selection:     "#f7ea1c",
	Trace:         "#ffd94a",
	EdgeDot:       "#5a6a8a",
	PlusBg:        "#23252d",
	PlusBgHi:      "#2d3140",
	PlusBgDelete:  "#6e2b22",
	PlusFg:        "#c8c9ce",
	NoLiveFg:      "#787b84",
	MenuBg:        "#16181f",
	MenuItemHi:    "#e8e9ee",
	Muted:         "#6c6f78",
	TileResize:    "#4a6fff",
	SwapArrow:     "#4a6fff",
	CloseWarn:     "#e0727a",
	SplitInactive: "#6c6f78",
	ScrimStroke:   "rgba(0, 0, 0, 0.55)",

	DoorBrokenTint:  "rgba(180, 40, 40, 0.38)",
	DoorWaitingTint: "rgba(40, 40, 46, 0.55)",
	DeadLinkVeil:    "rgba(12, 13, 17, 0.72)",
	DeadLink:        "#5c5f68",

	BarGridBand:      "#151b2e",
	BarTextBand:      "#1b2213",
	BarDirectoryBand: "#220e0d",
	BarEphemeralBand: "#1d1f24",
	BarInk:           "#dff4f4",
	CircleRim:        "#dff4f4",
	CrumbHere:        "#3aa8a8",
	CrumbIdle:        "#1d4a4a",
	CachedChipBg:     "#8a6d2f",
	CachedChipFg:     "#f4e3b2",

	TextFg:           "#d8d9de",
	ShellCursor:      "#c87a5a",
	PreviewLetterbox: "#000000",

	DocFg:       "#d8d9de",
	DocLink:     "#7a9fd4",
	DocCodeBg:   "#1c1d24",
	DocQuoteBar: "#3a4b5a",
	DocQuoteFg:  "#9ca0ad",
	DocRule:     "#3a4150",
	CodeKeyword: "#ff7b72",
	CodeString:  "#a5d6ff",
	CodeComment: "#8b949e",
	CodeNumber:  "#79c0ff",
	CodeTitle:   "#d2a8ff",
	CodeType:    "#ffa657",
	CodeAttr:    "#7ee787",

	Scrim:      "rgba(12, 13, 17, 0.72)",
	Border:     "#292c36",
	Surface:    "#1c1f29",
	SurfaceHi:  "#232634",
	PrimaryHi:  "#5b7eff",
	Dim:        "#8a8d97",
	SubtleText: "#b6b8c0",
	CardShadow: "rgba(0, 0, 0, 0.6)",
}

// light keeps every role's hue and inverts its lightness. The accent blue is
// the one shade held across both palettes.
var light = Palette{
	Bg:          "#f6f7fa",
	FileInnerBg: "#ffffff",

	ErrNoticeBg:    "#fbe0e2",
	ErrNoticeText:  "#9c1620",
	InfoNoticeBg:   "#e5eaff",
	InfoNoticeText: "#25407e",

	PaneBorder:       "#d5d8de",
	FocusBorder:      "#4a6fff",
	FocusBorderFaded: "#a9b8ff",

	DirectoryBorder:      "#8c2626",
	DirectoryBorderFaded: "#d9a0a0",
	DirectoryFill:        "#f8e8e6",

	GridLineInterior: "#d6dcec",

	MarkdownFill:      "#ecf3dc",
	MarkdownLine:      "#5f7430",
	MarkdownLineFaded: "#a7b783",
	URLFill:           "#f1e7f9",
	URLLine:           "#6d3f99",
	URLLineFaded:      "#b193ca",
	URLLiveLine:       "#8b3fd6",
	URLLiveLineFaded:  "#c09ce2",

	ShellBorder:      "#a2570f",
	ShellBorderFaded: "#d6ab78",
	ShellFill:        "#fcf0dc",

	WorkspaceFill:   "#e0f2f2",
	WorkspaceBorder: "#1a7a7a",
	AgentControl:    "#e06c00",

	EphemeralBorder:      "#70747d",
	EphemeralBorderFaded: "#b3b7bf",

	SourceLabelBg: "rgba(252, 250, 246, 0.86)",
	NoEntryFill:   "#c93030",
	NoEntryStroke: "#ffffff",
	Locked:        "#e3e3e8",
	FocusedTile:   "#a8731a",
	Selection:     "#d6c100",
	Trace:         "#7f4300",
	EdgeDot:       "#7d8aa6",
	PlusBg:        "#e7e8ee",
	PlusBgHi:      "#d4d8e6",
	PlusBgDelete:  "#f0b2aa",
	PlusFg:        "#3a3c44",
	NoLiveFg:      "#8d9099",
	MenuBg:        "#ffffff",
	MenuItemHi:    "#16181f",
	Muted:         "#83868e",
	TileResize:    "#4a6fff",
	SwapArrow:     "#4a6fff",
	CloseWarn:     "#c02e3a",
	SplitInactive: "#9a9da5",
	ScrimStroke:   "rgba(255, 255, 255, 0.72)",

	DoorBrokenTint:  "rgba(200, 60, 60, 0.24)",
	DoorWaitingTint: "rgba(210, 210, 216, 0.55)",
	DeadLinkVeil:    "rgba(246, 247, 250, 0.72)",
	DeadLink:        "#8d9099",

	BarGridBand:      "#e3e9f8",
	BarTextBand:      "#eef4e0",
	BarDirectoryBand: "#f3e0de",
	BarEphemeralBand: "#eceef2",
	BarInk:           "#1d2e2e",
	CircleRim:        "#ffffff",
	CrumbHere:        "#7fc9c9",
	CrumbIdle:        "#bfe0e0",
	CachedChipBg:     "#e6c67c",
	CachedChipFg:     "#4a3708",

	TextFg:           "#23252c",
	ShellCursor:      "#a3502a",
	PreviewLetterbox: "#e6e7ec",

	DocFg:       "#23252c",
	DocLink:     "#2a5ba8",
	DocCodeBg:   "#eef0f5",
	DocQuoteBar: "#c1cbd6",
	DocQuoteFg:  "#6a6e79",
	DocRule:     "#d2d6df",
	CodeKeyword: "#cf222e",
	CodeString:  "#0a3069",
	CodeComment: "#57606a",
	CodeNumber:  "#0550ae",
	CodeTitle:   "#6639ba",
	CodeType:    "#953800",
	CodeAttr:    "#116329",

	Scrim:      "rgba(120, 124, 136, 0.45)",
	Border:     "#d5d8e0",
	Surface:    "#edeff4",
	SurfaceHi:  "#e0e3ec",
	PrimaryHi:  "#3559e8",
	Dim:        "#6f727b",
	SubtleText: "#4a4d56",
	CardShadow: "rgba(40, 44, 60, 0.22)",
}

// Of is the one lookup from a theme to its colors.
func Of(t Theme) Palette {
	if t == Light {
		return light
	}
	return dark
}

// CSSVar is one custom property: the DOM stylesheet in web/index.html names
// these, so a color it wears has no second spelling there.
type CSSVar struct {
	Name  string
	Value string
}

// CSSVars renders the whole palette, so a field added here reaches the DOM
// without a second list. --gw-file-inner-bg is FileInnerBg.
func (p Palette) CSSVars() []CSSVar {
	v := reflect.ValueOf(p)
	t := v.Type()
	out := make([]CSSVar, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		out = append(out, CSSVar{Name: cssName(t.Field(i).Name), Value: v.Field(i).String()})
	}
	return out
}

// cssName lowercases a Go field name into --gw-kebab-case, treating a run of
// capitals (URL, DOM) as one word.
func cssName(field string) string {
	var b strings.Builder
	b.WriteString("--gw")
	runs := []rune(field)
	for i, r := range runs {
		upper := r >= 'A' && r <= 'Z'
		if upper && (i == 0 || !isUpper(runs[i-1]) || (i+1 < len(runs) && !isUpper(runs[i+1]))) {
			b.WriteByte('-')
		}
		if upper {
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isUpper(r rune) bool { return r >= 'A' && r <= 'Z' }
