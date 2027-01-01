package touchgest_test

// The device axis: every surface a press can land on, times every gesture,
// made with a mouse, with a finger and by an agent. The finger's gesture is
// the machine's output, the mouse's the events a mouse sends, and the
// agent's the mouse's events the page dispatches for it, marked the agent's
// (dragdrop.Agent); each is fed to the pure verdict that routes the
// surface's presses, which must give touch and the agent exactly the one
// action it gives the mouse, or the other one a decision on differs (for
// touch) or agentDiffers names. A cell no pure verdict can run, or one
// whose events carry Select on a surface whose Select arm is
// client/wasm/touch.go's, is not same, unless a decision leaves that finger
// gesture there to the browser (browsers), to nothing (nothing) or to what
// the machine gives it today (asToday). The count, the cells not same, the mouse gestures with no
// touch form and no decision, and the surfaces and bar actions no row names,
// is held at zero by test/boundary's TestDeviceAxisIsZero off
// TestDeviceAxis/count.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/gesture"
	"github.com/josephburnett/gridwell/client/pane"
	tg "github.com/josephburnett/gridwell/client/touchgest"
	"github.com/josephburnett/gridwell/client/wsbar"
)

var at = tg.Point{X: 100, Y: 100}

// deviceGesture is one gesture: the events a mouse sends for it, and the
// finger's form of it, made with fingers, played into a fresh machine.
type deviceGesture struct {
	name    string
	fingers int
	mouse   []tg.Action
	touch   func(m *tg.Machine) []tg.Action
}

func down(b int) tg.Action { return tg.Action{Kind: tg.MouseDown, Pos: at, Button: b} }
func move(b int) tg.Action {
	return tg.Action{Kind: tg.MouseMove, Pos: tg.Point{X: 130, Y: 100}, Button: b}
}
func up(b int) tg.Action { return tg.Action{Kind: tg.MouseUp, Pos: at, Button: b} }
func wheel(dy float64) tg.Action {
	return tg.Action{Kind: tg.Wheel, Pos: at, DeltaY: dy}
}

func plays(steps ...func(m *tg.Machine) []tg.Action) func(m *tg.Machine) []tg.Action {
	return func(m *tg.Machine) []tg.Action {
		var out []tg.Action
		for _, s := range steps {
			out = append(out, s(m)...)
		}
		return out
	}
}

func press(pts ...tg.Point) func(m *tg.Machine) []tg.Action {
	return func(m *tg.Machine) []tg.Action { return m.Start(pts, 0) }
}
func hold(m *tg.Machine) []tg.Action { return m.Timer(tg.HoldMs + 5) }
func drag(pts ...tg.Point) func(m *tg.Machine) []tg.Action {
	return func(m *tg.Machine) []tg.Action { return m.Move(pts, tg.HoldMs+50) }
}
func lift(m *tg.Machine) []tg.Action      { return m.End(nil, tg.HoldMs+100) }
func quickLift(m *tg.Machine) []tg.Action { return m.End(nil, tg.TwoTapMs/2) }

var (
	left  = tg.Point{X: 90, Y: 100}
	right = tg.Point{X: 110, Y: 100}
	away  = tg.Point{X: 130, Y: 100}
)

var deviceGestures = []deviceGesture{
	{"click", 1, []tg.Action{down(0), up(0)}, plays(press(at), quickLift)},
	{"drag", 1, []tg.Action{down(0), move(0), up(0)}, plays(press(at), drag(away), lift)},
	{"right-click", 1, []tg.Action{down(2), up(2)}, plays(press(at), hold, lift)},
	{"right-drag", 1, []tg.Action{down(2), move(2), up(2)}, plays(press(at), hold, drag(away), lift)},
	{"middle-click", 2, []tg.Action{down(1), up(1)}, plays(press(left, right), quickLift)},
	{"wheel in", 2, []tg.Action{wheel(-1)}, plays(press(left, right),
		drag(tg.Point{X: 80, Y: 100}, tg.Point{X: 120, Y: 100}), quickLift)},
	{"wheel out", 2, []tg.Action{wheel(1)}, plays(press(left, right),
		drag(tg.Point{X: 90, Y: 80}, tg.Point{X: 110, Y: 80}), quickLift)},
}

// mouseOnly are the mouse gestures a modifier key makes, with the touch form
// CLAUDE.md decides for each, "" where it decides none.
var mouseOnly = []struct{ gesture, decision string }{
	{"shift + click on a tile toggles it", `"on touch a long-press lifted in place toggles" (2026-10-15)`},
	{"shift + left-drag on the background sweeps a band", noFingerForm},
	{"ctrl or cmd + click descends in a split", noFingerForm},
	{"ctrl + right-drag links", noFingerForm},
	{"alt + wheel over a door zooms its inside", `"a finger has no alt, so a pinch always zooms the pane" (2026-11-20)`},
}

const noFingerForm = `"a finger has no form for the band, the split below or the link" (Joe, 2026-12-06, "None")`

// browsers is the CLAUDE.md lines, per surface, leaving the finger gestures
// they name there to the browser, which no pure verdict routes. Each is held
// true where it can be seen: the surface's claim (surface.claim) takes none
// of them into the machine, and web-touch.spec.ts's "a finger is the
// browser's" presses each with a finger and sees no pane gesture start, the key
// pad's keys in web-key-pad.spec.ts.
var browsers = map[string][]struct {
	decision string
	gestures []string
}{
	"editing textarea": {{oneFingerBrowsers, oneFinger}},
	"shell terminal":   {{oneFingerBrowsers, oneFinger}},
	"circle menu":      {{tapsBrowsers, tapAndRight}, {asIs, theRest}},
	"url prompt":       {{tapsBrowsers, tapAndRight}, {asIs, theRest}},
	"rendered view":    {{tapsBrowsers, tapAndRight}, {asIs, theRest}},
	"key pad":          {{padIsPhones, tapAndRight}, {padIsPhones, theRest}},
}

// nothing is the CLAUDE.md line, per surface, deciding that a finger gesture
// there does nothing: the surface's claim takes none of it into the machine,
// and the page cancels it for the browser (web/index.html), which
// web-phone-page.spec.ts sees leave the page unzoomed and web-touch.spec.ts's
// "a finger is the browser's" sees make no pane gesture.
var nothing = map[string]struct {
	decision string
	gestures []string
}{
	"circle menu":   {pinchNothing, pinches},
	"url prompt":    {pinchNothing, pinches},
	"rendered view": {pinchNothing, pinches},
	"key pad":       {pinchNothing, pinches},
}

const (
	oneFingerBrowsers = `"in a text shown raw and a live shell one finger is the browser's, with no right-button form" (Joe, 2026-12-06, "Browser's")`
	tapsBrowsers      = `"on the circle menu, the entry modal and a rendered text a finger taps, and has no right-button form" (Joe, 2026-12-06, "Browser's")`
	padIsPhones       = `"just on phones. open until i close it" (Joe, 2027-01-01): a key hears the browser's pointerdown, and no mouse has the pad`
	asIs              = `"on these five surfaces every finger gesture is as it is today: the browser's for one finger, and two fingers do what they do now" (Joe, 2026-12-06, "Leave as is")`
	pinchNothing      = `"on the circle menu, the entry modal and a rendered text a pinch does nothing, since on a phone the browser's pinch zooms the page" (Joe, 2026-12-17)`
)

var (
	oneFinger   = []string{"click", "drag", "right-click", "right-drag"}
	tapAndRight = []string{"click", "right-click", "right-drag"}
	theRest     = []string{"drag", "middle-click"}
	pinches     = []string{"wheel in", "wheel out"}
)

// asToday is asIs on a text shown raw and a live shell, whose two fingers
// reach the machine (tg.OverlayClaims): per gesture, what the canvas's pure
// verdict gives the finger today, where the mouse's press or wheel is the
// surface's own, the editor's or the terminal's. web-touch.spec.ts's "a finger
// is the browser's" sees each.
var asToday = map[string]map[string]string{
	"editing textarea": {"wheel in": wheelIgnored, "wheel out": wheelIgnored},
	"shell terminal":   {"middle-click": fmt.Sprint("press ", gesture.RouteAscend), "wheel in": wheelIgnored, "wheel out": wheelIgnored},
}

var wheelIgnored = fmt.Sprint("wheel ", gesture.WheelIgnore)

// asTodayHole is why the decided cell g over s, want for the finger, is not
// held: "" when the finger reaches the machine and the verdict gives it want,
// and no pure verdict routes the mouse's.
func asTodayHole(s surface, g deviceGesture, want string) string {
	if s.claim == nil || !s.claim(g.fingers) {
		return "decided as today's machine gesture, and the surface leaves the fingers to the browser"
	}
	tr, err := recordOf(g.touch(tg.New()))
	if err != nil {
		return "the finger's events: " + err.Error()
	}
	tr.touch = true
	if a, ok := s.route(tr); !ok || a != want {
		return fmt.Sprintf("decided %s for a finger, and the verdict gives %q", want, a)
	}
	mr, _ := recordOf(g.mouse)
	if a, ok := s.route(mr); ok {
		return "decided a difference, and a pure verdict routes the mouse's to " + a
	}
	return ""
}

// browsersHole is why the browser's cell g over s is not held: "" when the
// surface's claim leaves the finger's gesture to the browser.
func browsersHole(s surface, g deviceGesture) string {
	if s.claim != nil && s.claim(g.fingers) {
		return "decided the browser's, and the surface takes the finger into the machine"
	}
	return ""
}

// nothingHole is why the cell g over s, decided nothing, is not held: "" when
// the surface's claim leaves the finger out of the machine, as the browser's
// is, and the page cancels a move of two fingers for the browser.
func nothingHole(s surface, g deviceGesture) string {
	if h := browsersHole(s, g); h != "" {
		return h
	}
	if !pageCancelsPinch() {
		return "decided nothing, and web/index.html leaves a pinch to the browser"
	}
	return ""
}

// pageCancelsPinch reports whether the page cancels Safari's gesture events
// and a move of two fingers wherever it lands.
func pageCancelsPinch() bool {
	b, err := os.ReadFile(filepath.Join("..", "..", "web", "index.html"))
	page := string(b)
	return err == nil && strings.Contains(page, `"gesturestart"`) &&
		strings.Contains(page, "if (e.touches.length > 1) e.preventDefault();")
}

// record is what a verdict reads of a gesture: the button of its press,
// whether shift was held and whether it moved, and whether a finger made it.
type record struct {
	button  int // -1 for a wheel
	shift   bool
	moved   bool
	selects bool
	touch   bool
	agent   bool
}

// device is the press's device as the drop verdict reads it.
func (r record) device() dragdrop.Device {
	switch {
	case r.touch:
		return dragdrop.Touch
	case r.agent:
		return dragdrop.Agent
	}
	return dragdrop.Mouse
}

func recordOf(as []tg.Action) (record, error) {
	r := record{button: -1}
	if len(as) == 0 {
		return r, fmt.Errorf("no events")
	}
	pressed, released := false, false
	for _, a := range as {
		switch a.Kind {
		case tg.MouseDown:
			if pressed {
				return r, fmt.Errorf("two presses")
			}
			pressed, r.button = true, a.Button
		case tg.MouseUp:
			released = true
		case tg.MouseMove:
			r.moved = true
		case tg.Select:
			r.selects = true
		}
	}
	if pressed != released {
		return r, fmt.Errorf("a press with no release")
	}
	return r, nil
}

// verdict is a surface's pure routing of one record, ok false where only the
// shim routes it.
type verdict func(r record) (action string, ok bool)

// surface is one place a press lands: listener is the client/wasm file whose
// listener takes it, selects the CLAUDE.md line deciding what Select does
// there, if any, selectRouted whether the shim hands touch's Select to
// route as the mouse's shift + left press, and claim the count of fingers its
// touch install takes into the machine, nil where it has none.
type surface struct {
	name         string
	listener     string
	route        verdict
	selects      string
	selectRouted bool
	claim        func(fingers int) bool
}

// differs is the CLAUDE.md line, per surface, deciding that its pure verdict
// gives a finger another action than the mouse's.
var differs = map[string]string{
	"door tile": `"a finger does not move or delete a file" (2026-11-08)`,
}

// agentDiffers is the CLAUDE.md line, per surface, deciding that its verdict
// gives an agent another action than the mouse's. Everywhere else the
// agent's events are the mouse's, into the same listener, so a surface only
// the shim routes routes the agent's as the mouse's.
var agentDiffers = map[string]string{
	"shell tile":          shellsOut,
	"shell terminal":      shellsOut,
	"bar: key pad button": shellsOut,
	"key pad":             shellsOut,
}

const shellsOut = `"let's lift all but shells. for both sets." (Joe, 2026-12-19): an agent's right-drop onto a shell is refused, its press on a live terminal reaches the pane, never the terminal, and the key pad is refused it`

func shimOnly(record) (string, bool) { return "", false }

// every is the canvas's claim, and a bar button's: it takes every touch into
// the machine (installOverlayTouch with no claim).
func every(int) bool { return true }

// barRegion routes through wsbar.RouteClick at x on a 400-wide bar holding a
// workspace tile crumb, two chain crumbs, each standing for a tile, a title
// at 200..280 and the button beside the slot at 300..328; a wheel in the band is gesture.ClassifyWheel's. Every
// bar surface's Select is routed (bottomBarSelect).
func barRegion(zone wsbar.Zone, x float64) verdict {
	return func(r record) (string, bool) {
		if r.button < 0 {
			return fmt.Sprint("wheel ", gesture.ClassifyWheel(gesture.WheelInput{Zone: zone})), true
		}
		h := wsbar.RouteClick(wsbar.Click{
			Button: r.button, Shift: r.shift, X: x, Zone: zone, BarW: 400,
			Segments: []wsbar.Segment{
				{Index: 0, X: 0, W: wsbar.BoundaryW},
				{Index: 1, X: wsbar.BoundaryW, W: wsbar.RowH},
				{Index: 2, X: wsbar.BoundaryW + wsbar.RowH, W: wsbar.RowH},
			},
			Chain: []pane.NavCrumb{
				{Workspace: true, WsLevel: 1, TileID: "ws", GridID: "g/0"},
				{Crumb: pane.Crumb{TileID: "w1", ParentAnchor: "g/1"}},
				{Crumb: pane.Crumb{TileID: "w2", ParentAnchor: "g/1", ParentPath: []string{"w1"}}},
			},
			TitleX: 200, TitleW: 80, TitleOK: true, SlotMenu: true,
			BesideX: 300, BesideW: 28, BesideOK: true,
		})
		// A crumb drag's bare release is the click it would be.
		barActions[h.Action], barActions[h.Bare] = true, true
		return fmt.Sprint("bar ", h.Action), true
	}
}

// keyPadButton is the file information button's place on a live shell's
// descent, whose press an agent is refused. That it is drawn for a coarse
// pointer alone is barslot.DecideBeside's.
func keyPadButton(r record) (string, bool) {
	out, ok := barRegion(wsbar.ZoneBar, 310)(r)
	if out == fmt.Sprint("bar ", wsbar.ActionBeside) {
		out += " " + dragdrop.PadRefusal(r.device())
	}
	return out, ok
}

// padKey is a press on a key of the pad.
func padKey(r record) (string, bool) {
	return "key " + dragdrop.PadRefusal(r.device()), r.button == 0
}

var barActions = map[wsbar.Action]bool{}

// onCanvas routes a press through gesture.RoutePress at the surface's facts,
// a right press it gives the pane on through gesture.Classify at right, and a
// wheel through gesture.ClassifyWheel; left, when not nil, takes a left
// press's route on to the verdict its release or landing reads.
func onCanvas(at gesture.PressInput, right gesture.Input, left func(r record, route gesture.Route) string, wheel gesture.WheelInput) verdict {
	return func(r record) (string, bool) {
		if r.button < 0 {
			return fmt.Sprint("wheel ", gesture.ClassifyWheel(wheel)), true
		}
		at.Button, at.Shift = r.button, r.shift
		route := gesture.RoutePress(at)
		switch {
		case route == gesture.RouteRight:
			return fmt.Sprint("right ", gesture.Classify(right)), true
		case r.button == 0 && left != nil:
			return left(r, route), true
		}
		return fmt.Sprint("press ", route), true
	}
}

// tileLeft takes a left drag of a tile through dragdrop.DecideDrop, a
// Gridwell door and a directory's door each onto another directory's grid and
// onto the trashcan, and its release in place through gesture.DecideTileClick.
func tileLeft(r record, route gesture.Route) string {
	switch {
	case route != gesture.RouteDrag:
		return fmt.Sprint("press ", route)
	case !r.moved:
		// A text's click on a link its rendered preview draws opens it below.
		return fmt.Sprint("click ", gesture.DecideTileClick(gesture.ClickInput{Door: true}), " ",
			gesture.DecideTileClick(gesture.ClickInput{ContentDescent: true, RenderedLink: true}))
	}
	var out []string
	for _, file := range []bool{false, true} {
		for _, trash := range []bool{false, true} {
			out = append(out, fmt.Sprint(dragdrop.DecideDrop(dragdrop.DropInput{Started: true, TileID: "7",
				HasTarget: !trash, OverDelete: trash, Device: r.device(), CarriesFile: file})))
		}
	}
	return "drag " + strings.Join(out, "/")
}

// contentCanvas is the canvas's routing at a point over a content descent's
// live surface: where touch.go dispatches a finger's middle press and wheel.
var contentCanvas = onCanvas(gesture.PressInput{OverPane: true, Content: true}, gesture.Input{}, nil,
	gesture.WheelInput{TextFocused: true, InContentBox: true})

// textEditor routes a press on the raw editor through gesture.ClaimTextPress,
// and one it hands the canvas through gesture.RoutePress, as the canvas
// routes a finger's middle press. A mouse wheel scrolls the editor itself.
func textEditor(r record) (string, bool) {
	if r.button < 0 && !r.touch {
		return "", false
	}
	if c := gesture.ClaimTextPress(r.button, true, true); r.button >= 0 && c != gesture.TextPressCanvas {
		return fmt.Sprint("editor ", c), true
	}
	return contentCanvas(r)
}

// shellTerminal routes a finger's press and wheel at the canvas; the mouse's,
// but for the right button's, which no finger makes there, are the
// terminal's. An agent's go to the terminal's host (agentTarget), which
// routes them as the canvas does a content descent's.
func shellTerminal(r record) (string, bool) {
	if !r.touch && !r.agent {
		return "", false
	}
	return contentCanvas(r)
}

// shellTile takes a drag over a shell tile through dragdrop.DecideDrop: a
// right-drop pastes, a left-drop is refused.
func shellTile(r record) (string, bool) {
	if r.button < 0 || !r.moved {
		return onCanvas(gesture.PressInput{OverPane: true, Shown: true, OverTile: true}, gesture.Input{}, nil, gesture.WheelInput{})(r)
	}
	intent := dragdrop.IntentCopy
	if r.button == 0 {
		intent = dragdrop.IntentMove
	}
	return fmt.Sprint("drop ", dragdrop.DecideDrop(dragdrop.DropInput{Started: true, TileID: "7", HasTarget: true,
		Intent: intent, PasteTarget: true, PasteShell: true, Device: r.device()})), true
}

func deviceSurfaces() []surface {
	door := gesture.WheelInput{OverEnterableDoor: true}
	grid := gesture.Input{InGridView: true}
	shown := gesture.PressInput{OverPane: true, Shown: true}
	return []surface{
		{"notice row", "input.go", onCanvas(gesture.PressInput{OverNotices: true}, grid, nil, gesture.WheelInput{OffPane: true}), "", true, every},
		{"bar: + circle", "input.go", barRegion(wsbar.ZoneBar, 380), "", true, every},
		{"bar: file information button", "input.go", barRegion(wsbar.ZoneBar, 310), "", true, every},
		{"bar: key pad button", "input.go", keyPadButton, "", true, every},
		{"bar: title", "input.go", barRegion(wsbar.ZoneBar, 210), "", true, every},
		{"bar: name beside the title", "input.go", barRegion(wsbar.ZoneBar, 190), "", true, every},
		{"bar: workspace tile crumb", "input.go", barRegion(wsbar.ZoneBar, 10), "", true, every},
		{"bar: crumb", "input.go", barRegion(wsbar.ZoneBar, wsbar.BoundaryW+2), "", true, every},
		{"bar: current crumb", "input.go", barRegion(wsbar.ZoneBar, wsbar.BoundaryW+wsbar.RowH+2), "", true, every},
		{"band beside the bar", "input.go", barRegion(wsbar.ZoneBand, 0), "", true, every},
		// A swatch of the open menu, over a grid.
		{"+ menu", "input.go", onCanvas(gesture.PressInput{InMenu: true, OverSwatch: true, OverPane: true, Shown: true},
			grid, nil, gesture.WheelInput{OverMenu: true}), "", true, every},
		{"pane edge", "input.go", onCanvas(gesture.PressInput{OverPane: true, Shown: true, OnDivider: true},
			gesture.Input{InGridView: true, Region: pane.RegionSplitTop}, nil, gesture.WheelInput{}), "", true, every},
		{"door tile", "input.go", onCanvas(gesture.PressInput{OverPane: true, Shown: true, OverTile: true},
			gesture.Input{InGridView: true, OverTile: true, InTileCenter: true}, tileLeft, door),
			`"on touch a long-press lifted in place toggles" (2026-10-15)`, true, every},
		{"grid background", "input.go", onCanvas(shown, grid, nil, gesture.WheelInput{}), "", true, every},
		{"shell tile", "input.go", shellTile, "", true, every},
		// Any press lands its focus alone while a transition animates; touch's
		// Select there finds no armed drag, as the mouse's shift press arms none.
		{"any pane mid-transition", "input.go", func(r record) (string, bool) {
			if r.button < 0 {
				return fmt.Sprint("wheel ", gesture.ClassifyWheel(gesture.WheelInput{})), true
			}
			return fmt.Sprint("press focuses, gesture ", gesture.PressStartsGesture(true)), true
		}, "", true, every},
		{"live content", "input.go", onCanvas(gesture.PressInput{OverPane: true, Content: true}, gesture.Input{},
			func(r record, route gesture.Route) string {
				return fmt.Sprint("press ", route, " land ", gesture.Land(gesture.SurfaceRawText, true))
			}, gesture.WheelInput{TextFocused: true, InContentBox: true}), "", true, every},
		{"circle menu", "circle_menu.go", shimOnly, "", false, nil},
		{"key pad", "key_pad.go", padKey, "", false, nil},
		{"editing textarea", "overlay_mouse.go", textEditor, "", false, tg.OverlayClaims},
		{"bar: text mode toggle", "input.go", barRegion(wsbar.ZoneBar, 380), "", true, every},
		{"rendered view", "rendered_overlay.go", shimOnly, "", false, nil},
		{"shell terminal", "shell_stream_client.go", shellTerminal, "", false, tg.OverlayClaims},
		{"url prompt", "url_modal.go", shimOnly, "", false, nil},
	}
}

// cell is the verdict on one gesture over one surface: "" when touch yields
// the mouse's one action through the same pure verdict.
func cell(s surface, g deviceGesture) string {
	for _, b := range browsers[s.name] {
		if slices.Contains(b.gestures, g.name) {
			return browsersHole(s, g)
		}
	}
	if n, ok := nothing[s.name]; ok && slices.Contains(n.gestures, g.name) {
		return nothingHole(s, g)
	}
	if want, ok := asToday[s.name][g.name]; ok {
		return asTodayHole(s, g, want)
	}
	mr, err := recordOf(g.mouse)
	if err != nil {
		return "the mouse's events: " + err.Error()
	}
	tr, err := recordOf(g.touch(tg.New()))
	if err != nil {
		return "the finger's events: " + err.Error()
	}
	tr.touch = true
	if tr.selects && s.selectRouted {
		// The Select is the mouse's shift + left press, through one verdict;
		// what is left of the gesture is compared as any other.
		if _, ok := s.route(record{button: 0, shift: true}); !ok {
			return "touch's Select reaches no verdict"
		}
		tr.selects = false
	}
	if tr.selects {
		if s.selects != "" {
			return "touch toggles the tile, decided by " + s.selects + ", in an arm only client/wasm/touch.go runs"
		}
		return "touch adds Select, whose arm only client/wasm/touch.go runs"
	}
	ma, mok := s.route(mr)
	ta, tok := s.route(tr)
	switch {
	case !mok || !tok:
		return "only the shim routes it"
	case ma != ta && differs[s.name] == "":
		return fmt.Sprintf("the mouse does %s, touch %s", ma, ta)
	}
	return ""
}

// agentCell is the verdict on one gesture over one surface made by an agent:
// "" when it yields the mouse's one action, or the mouse's events reach the
// same listener and no pure verdict routes either.
func agentCell(s surface, g deviceGesture) string {
	mr, err := recordOf(g.mouse)
	if err != nil {
		return "the mouse's events: " + err.Error()
	}
	ar := mr
	ar.agent = true
	ma, mok := s.route(mr)
	aa, aok := s.route(ar)
	switch {
	case agentDiffers[s.name] != "":
		return ""
	case mok != aok || ma != aa:
		return fmt.Sprintf("the mouse does %s, the agent %s", ma, aa)
	}
	return ""
}

// agentDiffersAnywhere reports whether some gesture over s gives the agent
// another action than the mouse's.
func agentDiffersAnywhere(s surface) bool {
	for _, g := range deviceGestures {
		mr, _ := recordOf(g.mouse)
		ar := mr
		ar.agent = true
		ma, mok := s.route(mr)
		aa, aok := s.route(ar)
		if mok != aok || ma != aa {
			return true
		}
	}
	return false
}

// touchDiffers reports whether some gesture's pure verdict over s gives a
// finger another action than the mouse's.
func touchDiffers(s surface) bool {
	for _, g := range deviceGestures {
		mr, _ := recordOf(g.mouse)
		tr, _ := recordOf(g.touch(tg.New()))
		tr.touch = true
		ma, mok := s.route(mr)
		ta, tok := s.route(tr)
		if mok && tok && ma != ta {
			return true
		}
	}
	return false
}

// listenerFiles are the client/wasm files that listen for a press or a click,
// by addEventListener or the shim's listen.
func listenerFiles(t *testing.T) []string {
	t.Helper()
	dir := filepath.Join("..", "wasm")
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "touch.go" {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return !found
			}
			event := call.Args[1]
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Value == `"addEventListener"` && len(call.Args) > 2 {
				event = call.Args[1]
			} else if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "listen" {
				return !found
			}
			if lit, ok := event.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, _ := strconv.Unquote(lit.Value); s == "mousedown" || s == "click" {
					found = true
				}
			}
			return !found
		})
		if found {
			out = append(out, filepath.Base(path))
		}
	}
	return out
}

// installsTouch reports whether the client/wasm file installs a touch
// listener of its own or the shared translation.
func installsTouch(t *testing.T, file string) bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "wasm", file), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			found = found || n.Sel.Name == "installOverlayTouch" || n.Sel.Name == "installTextareaTouch"
		case *ast.BasicLit:
			// touchAction is a style, which hears nothing.
			found = found || strings.HasPrefix(n.Value, `"touch`) && n.Value != `"touchAction"`
		}
		return !found
	})
	return found
}

// TestDeviceAxis runs every cell; a cell not same is logged under the count,
// which test/boundary fails on.
func TestDeviceAxis(t *testing.T) {
	surfaces := deviceSurfaces()
	var holes []string
	for _, s := range surfaces {
		for _, g := range deviceGestures {
			if why := cell(s, g); why != "" {
				holes = append(holes, fmt.Sprintf("%s, %s: %s", s.name, g.name, why))
			}
			if why := agentCell(s, g); why != "" {
				holes = append(holes, fmt.Sprintf("%s, %s by an agent: %s", s.name, g.name, why))
			}
		}
	}
	for _, s := range surfaces {
		if _, ok := browsers[s.name]; ok && s.claim == nil && installsTouch(t, s.listener) {
			holes = append(holes, s.name+": decided the browser's, and client/wasm/"+s.listener+" installs touch")
		}
		if differs[s.name] != "" && !touchDiffers(s) {
			holes = append(holes, s.name+": decided to differ on touch, and no gesture does")
		}
		if agentDiffers[s.name] != "" && !agentDiffersAnywhere(s) {
			holes = append(holes, s.name+": decided to differ for an agent, and no gesture does")
		}
	}
	for _, m := range mouseOnly {
		if m.decision == "" {
			holes = append(holes, m.gesture+": no touch form and no decision")
		}
	}
	for _, file := range listenerFiles(t) {
		if !slices.ContainsFunc(surfaces, func(s surface) bool { return s.listener == file }) {
			holes = append(holes, "client/wasm/"+file+": a press listener no surface names")
		}
	}
	for a := wsbar.ActionNone; a <= wsbar.ActionBeside; a++ {
		// Pass hands the press to the surfaces under the bar, which are rows.
		if a != wsbar.ActionPass && !barActions[a] {
			holes = append(holes, fmt.Sprintf("wsbar action %d: no cell reaches it", a))
		}
	}
	sort.Strings(holes)
	t.Run("count", func(t *testing.T) {
		for _, h := range holes {
			t.Log(h)
		}
		t.Logf("device axis count: %d", len(holes))
	})
}
