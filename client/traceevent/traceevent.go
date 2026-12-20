// Package traceevent spells the client's trace records: one constructor per
// thing the shim does, so what a dump can say is declared here rather than in
// syscall/js glue.
package traceevent

import (
	"strconv"
	"strings"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/gwerr"
	"github.com/josephburnett/gridwell/api/tracewire"
	"github.com/josephburnett/gridwell/client/clientsync"
	"github.com/josephburnett/gridwell/client/dragdrop"
	"github.com/josephburnett/gridwell/client/errsurface"
	"github.com/josephburnett/gridwell/client/nav"
	"github.com/josephburnett/gridwell/client/shellconn"
)

// Event is one record's own fields; the ring stamps the rest.
type Event struct {
	Src, Kind, Msg string
	KV             map[string]string
}

// Ids go in KV, where a reader joins on them; everything else is prose in Msg.
func kv(pairs ...string) map[string]string {
	m := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			m[pairs[i]] = pairs[i+1]
		}
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

// Startup is the page's way to its first record, each in ms since the page's
// time origin: the module's fetch started, its bytes in, it compiled and
// instantiated, and Go began. web/index.html marks the first three.
type Startup struct {
	FetchMs, ReadyMs, GoMs float64
	Bytes                  int
}

// Boot is the client's first record: the build it runs (see
// tracewire.BuildCommit), the browser running it and its startup.
func Boot(commit, goVersion, userAgent string, s Startup) Event {
	ms := func(v float64) string { return strconv.FormatFloat(v, 'f', 0, 64) }
	return Event{Src: "client", Kind: tracewire.KindBoot, Msg: "client boots",
		KV: kv("commit", commit, "go", goVersion, "ua", userAgent, "fetch_ms", ms(s.FetchMs),
			"fetched_bytes", strconv.Itoa(s.Bytes), "ready_ms", ms(s.ReadyMs), "go_ms", ms(s.GoMs))}
}

// Unload is the page going away, a reload or a quit: beacons is how many
// writes it sent by beacon on the way out, which no rpc record shows.
func Unload(beacons int) Event {
	return Event{Src: "client", Kind: "unload", Msg: "page unloads",
		KV: kv("beacons", strconv.Itoa(beacons))}
}

// NodeBuild is the build the node's handshake named, beside the client's own
// on its boot record.
func NodeBuild(node string) Event {
	return Event{Src: "client", Kind: "handshake", Msg: "node runs " + shortOrUnstamped(node),
		KV: kv("node", node)}
}

// OtherBuild is the API refusing this page's build and what the page did
// about it (nodebuild.Decide).
func OtherBuild(client, node, verdict string) Event {
	return Event{Src: "client", Kind: "build", Msg: "the node runs " + shortOrUnstamped(node) +
		", this page " + shortOrUnstamped(client) + ": " + verdict,
		KV: kv("client", client, "node", node, "verdict", verdict)}
}

func shortOrUnstamped(build string) string {
	if build == "" {
		return "no build"
	}
	return tracewire.ShortCommit(build)
}

// Notice is a user-visible notice, under the source that raised it.
func Notice(sev errsurface.Severity, source, message string) Event {
	s := "error"
	if sev == errsurface.Info {
		s = "info"
	}
	return Event{Src: source, Kind: "notice", Msg: message, KV: kv("sev", s)}
}

// How a notice came down: its condition healed, the user pressed it away, or
// its deadline passed.
const (
	ClearResolve = "resolve"
	ClearDismiss = "dismiss"
	ClearExpire  = "expire"
)

// NoticeClear is a notice leaving the row, under the source that raised it, so
// a dump says how long the user saw it.
func NoticeClear(source, how string) Event {
	return Event{Src: source, Kind: "notice-clear", Msg: how, KV: kv("how", how)}
}

// Log is a console line, under the tag it was written with.
func Log(tag, message string) Event {
	return Event{Src: strings.Trim(tag, "[]"), Kind: "log", Msg: message}
}

// The reasons a draw is asked for, each naming the site that asks. A paint
// that came from nowhere is the twitch, so the reason is the record.
const (
	WhyAnimation  = "ghost animation"
	WhyTransition = "pane transition"
	WhyGhost      = "ghost lerp"
	WhyTraceFade  = "ascent trace fade"
	WhyNotice     = "notice row"
	WhyGridLoaded = "grid loaded"
	WhyContent    = "content loaded"
	WhyPreview    = "preview decoded"
	WhyMirror     = "live surface mirrored"
	WhyRaster     = "rendered preview rasterized"
	WhyEvent      = "event applied"
	WhyDrag       = "drag snap"
	WhyReask      = "latched read re-asked"
	WhySelection  = "selection reconciled"
	WhyWheel      = "wheel"
	WhyPointer    = "pointer move"
	WhyPress      = "press"
	WhyDrop       = "drop landed"
	WhyLive       = "live surface changed"
	WhyInput      = "input opened or closed"
	WhyMenu       = "menu changed"
	WhyLanded     = "navigation landed"
	WhyTheme      = "theme changed"
	WhyKey        = "key"
	WhyResize     = "window resized"
	WhyCommand    = "agent command"
)

// DrawAsks is the paint asked for and not yet drawn. Asks coalesce, so the
// first reason is the draw's and the count says how many sites wanted it.
type DrawAsks struct {
	why        string
	n          int
	input, now bool
}

// DrawNow is a paint made at once, inside the handler that asked, because
// what it un-parks or hides must be true before the handler returns.
func DrawNow(why string) DrawAsks { return DrawAsks{why: why, n: 1, now: true} }

// Ask records one ask and reports whether it is the first, the one that must
// request the draw.
func (f *DrawAsks) Ask(why string) bool {
	f.n++
	f.input = f.input || why == WhyWheel || why == WhyPointer
	if f.n > 1 {
		return false
	}
	f.why = why
	return true
}

// InputAsked reports a paint an input event asked for and not yet drawn; an
// animation's ask does not count, since it asks again every frame.
func (f DrawAsks) InputAsked() bool { return f.input }

// Take clears the asks, so an ask made during the draw arms the next draw.
func (f *DrawAsks) Take() DrawAsks {
	t := *f
	*f = DrawAsks{}
	return t
}

// Drawn is the one record of a draw.
func (f DrawAsks) Drawn(ms float64) Event {
	return Event{Src: "render", Kind: "draw", Msg: f.why,
		KV: kv("asks", strconv.Itoa(f.n), "ms", strconv.FormatFloat(ms, 'f', 1, 64), "now", map[bool]string{true: "true"}[f.now])}
}

// Framing is one settled viewport writeback. tileID is empty for a root grid,
// whose own row owns the framing.
func Framing(gridID, tileID string, cx, cy, zoom float64) Event {
	return Event{Src: "framing", Kind: "persist",
		Msg: "center " + f(cx) + "," + f(cy) + " zoom " + f(zoom),
		KV:  kv("grid", gridID, "tile", tileID)}
}

func f(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }

// EventsOpen is the event stream opening; resync says a gap came before it,
// so every held grid is read again (EventsResync).
func EventsOpen(resync bool) Event {
	msg := map[bool]string{true: "stream reopens after a gap", false: "stream opens"}[resync]
	return Event{Src: "events", Kind: "open", Msg: msg, KV: kv("resync", strconv.FormatBool(resync))}
}

// EventsEnd is an open stream ending: reason "clean" when the node closed it,
// "broken" with the error otherwise.
func EventsEnd(err error) Event {
	if err == nil {
		return Event{Src: "events", Kind: "end", Msg: "the node ended the stream", KV: kv("reason", "clean")}
	}
	return Event{Src: "events", Kind: "end", Msg: err.Error(), KV: kv("reason", "broken")}
}

// EventsResync is the re-read a gap owes: n grids asked again from source,
// "every" when the gap was the whole stream's.
func EventsResync(source string, n int) Event {
	if source == "" {
		source = "every"
	}
	return Event{Src: "events", Kind: "resync", Msg: strconv.Itoa(n) + " grids re-read",
		KV: kv("source", source, "n", strconv.Itoa(n))}
}

// EventRecv and EventApplied bracket one Subscribe event: what arrived, and
// whether folding it in changed anything on screen.
func EventRecv(ev *pb.Event) Event {
	name, id := payloadOf(ev)
	return Event{Src: "events", Kind: "recv", Msg: name, KV: kv("id", id)}
}

func EventApplied(ev *pb.Event) Event {
	name, id := payloadOf(ev)
	return Event{Src: "events", Kind: "apply", Msg: name, KV: kv("id", id)}
}

// EventRefetch is the read an event asked for.
func EventRefetch(gridID string) Event {
	return Event{Src: "events", Kind: "refetch", Msg: "grid", KV: kv("grid", gridID)}
}

// payloadOf names an event and the entity it is about. An unnamed arm is a
// payload the proto gained and this table did not.
func payloadOf(ev *pb.Event) (name, id string) {
	switch p := ev.GetPayload().(type) {
	case *pb.Event_TileChanged:
		return "tile changed", p.TileChanged.GetTile().GetId()
	case *pb.Event_TileRemoved:
		return "tile removed", p.TileRemoved.GetTileId()
	case *pb.Event_GridChanged:
		return "grid changed", p.GridChanged.GetGridId()
	case *pb.Event_GridFramingChanged:
		return "grid framing changed", p.GridFramingChanged.GetGridId()
	case *pb.Event_SelectionChanged:
		return "selection changed", p.SelectionChanged.GetGridId()
	case *pb.Event_Command:
		return "command " + p.Command.GetKind(), p.Command.GetId()
	case *pb.Event_Control:
		return "control " + p.Control.GetState(), p.Control.GetAskId()
	case *pb.Event_Needed:
		return "needed", strings.Join(p.Needed.GetTileIds(), " ")
	case *pb.Event_SourceHealth:
		h := "namespace unhealthy"
		if p.SourceHealth.GetHealthy() {
			h = "namespace healthy"
		}
		return h, p.SourceHealth.GetUuid()
	}
	return "unknown payload", ""
}

// Control is the page's control state moving, and why: told by the node,
// approved, denied or taken back.
func Control(state, name, why string) Event {
	return Event{Src: "control", Kind: "state", Msg: state + " " + why, KV: kv("state", state, "name", name, "why", why)}
}

// Command is the page's answer to an agent's command, by its id.
func Command(id, kind, verdict string) Event {
	return Event{Src: "control", Kind: "command", Msg: kind + " " + verdict, KV: kv("id", id, "kind", kind, "verdict", verdict)}
}

// AgentInput is an agent's command played as input: where its target landed
// on screen, where a drag is released, and its button, wheel or keys; the
// press's own records follow it.
func AgentInput(id, kind string, x, y, toX, toY float64, detail string) Event {
	return Event{Src: "control", Kind: "input", Msg: kind + " at " + f(x) + "," + f(y) + " " + detail,
		KV: kv("id", id, "kind", kind, "x", f(x), "y", f(y), "to_x", f(toX), "to_y", f(toY), "detail", detail)}
}

// OutboxPark is a write the server never answered, now owed; OutboxDrain is
// the kick that re-posts what is owed.
func OutboxPark(op, id string) Event {
	return Event{Src: "outbox", Kind: "park", Msg: op, KV: kv("id", id)}
}

// OutboxRollback is an optimistic write the client took back: the verdict
// (clientsync.Outcome) refused it, so what the screen showed ahead of the
// node is undone. id is the entity the write named, grid the grid it re-reads.
func OutboxRollback(op, id, gridID string, o clientsync.Outcome) Event {
	return Event{Src: "outbox", Kind: "rollback", Msg: op,
		KV: kv("op", op, "id", id, "grid", gridID, "outcome", o.String())}
}

func OutboxDrain(n int) Event {
	return Event{Src: "outbox", Kind: "drain", Msg: strconv.Itoa(n) + " owed"}
}

// SrcURL and SrcShell are the live surfaces' src, on their state records
// and their console lines alike.
const (
	SrcURL   = "url"
	SrcShell = "shell"
)

// URLOpen, URLClose, ShellOpen, ShellClose and ShellExit are the live
// surfaces' state changes: a descent that went live, and what ended it. A
// view opens on an address, which the record carries.
func URLOpen(paneID, tileID, address string) Event {
	return Event{Src: SrcURL, Kind: "open", Msg: "live view opens", KV: kv("pane", paneID, "tile", tileID, "url", address)}
}

func URLClose(paneID, tileID string, freeze bool) Event {
	return Event{Src: SrcURL, Kind: "close", Msg: closeMsg[freeze], KV: kv("pane", paneID, "tile", tileID)}
}

// URLReload is a live view loading its page again because its source changed
// it.
func URLReload(paneID, tileID string) Event {
	return Event{Src: SrcURL, Kind: "reload", Msg: "live view reloads its changed page", KV: kv("pane", paneID, "tile", tileID)}
}

// URLMove is a live view handed to another pane with its page.
func URLMove(fromPaneID, toPaneID, tileID string) Event {
	return Event{Src: SrcURL, Kind: "move", Msg: "live view moves",
		KV: kv("pane", toPaneID, "from", fromPaneID, "tile", tileID)}
}

// ShellMove is a live terminal handed to another pane with its socket.
func ShellMove(fromPaneID, toPaneID, tileID string) Event {
	return Event{Src: SrcShell, Kind: "move", Msg: "live terminal moves",
		KV: kv("pane", toPaneID, "from", fromPaneID, "tile", tileID)}
}

func ShellOpen(paneID, tileID string) Event {
	return Event{Src: SrcShell, Kind: "open", Msg: "stream opens", KV: kv("pane", paneID, "tile", tileID)}
}

// ShellWork is what a terminal did since it opened: its mirror frames and the
// bytes written to it.
type ShellWork struct {
	Mirror  Mirror
	Written int
}

func (w ShellWork) pairs(paneID, tileID string) []string {
	return append([]string{"pane", paneID, "tile", tileID, "written_bytes", strconv.Itoa(w.Written)}, w.Mirror.pairs("mirror_")...)
}

// ShellClose is this client closing the stream, with the terminal's work.
func ShellClose(paneID, tileID string, freeze bool, w ShellWork) Event {
	return Event{Src: SrcShell, Kind: "close", Msg: closeMsg[freeze], KV: kv(w.pairs(paneID, tileID)...)}
}

// ShellExit is the far end going away, which is not this client closing the
// stream: tmuxGone says the tmux went with it, dropped that the socket broke
// with nothing said and the pane rejoins (ShellRejoin).
func ShellExit(paneID, tileID, message string, tmuxGone, dropped bool, w ShellWork) Event {
	if tmuxGone {
		message += " (tmux gone)"
	}
	if dropped {
		message += " (dropped)"
	}
	return Event{Src: SrcShell, Kind: "exit", Msg: message, KV: kv(w.pairs(paneID, tileID)...)}
}

// ShellRejoin is a pane whose shell dropped going live again, now that the
// node's event stream is back.
func ShellRejoin(paneID, tileID string) Event {
	return Event{Src: SrcShell, Kind: "rejoin", Msg: "rejoins after a drop", KV: kv("pane", paneID, "tile", tileID)}
}

// SrcPreview is the src of a live surface's captures for its row's preview
// on the node; see Totals.Capture.
const SrcPreview = "preview"

// Why a live surface is captured for its row's preview: each way it stops
// being live, a copy of a live page, which copies the page as it is, and,
// while it stays live, another screen needing it (pane.Fresh) or an agent's
// read of it.
const (
	CaptureAscent    = "ascent"
	CaptureFreeze    = "freeze"
	CaptureTakenOver = "taken over"
	CaptureReplaced  = "replaced"
	CapturePaneGone  = "pane closed"
	CaptureOrphaned  = "orphaned"
	CaptureUnload    = "unload"
	CaptureCopy      = "copy"
	CaptureNeeded    = "needed"
	CaptureAsked     = "asked"
)

// Why a capture posts no preview.
const (
	SkipNoFrame = "the surface gave no frame"
	SkipNotKept = "the close keeps no capture"
)

// LocalEcho is a shell's local echo turning showing on or off, flip, or a
// summary of its guesses (shellconn.LocalEcho), so a dump says whether it
// helped.
func LocalEcho(paneID, tileID string, s shellconn.LocalEchoStats, flip bool) Event {
	msg := "local echo summary"
	if flip {
		msg = map[bool]string{true: "local echo shows", false: "local echo stops showing"}[s.Showing]
	}
	m := kv("pane", paneID, "tile", tileID,
		"made", strconv.Itoa(s.Made), "confirmed", strconv.Itoa(s.Confirmed), "wrong", strconv.Itoa(s.Wrong),
		"delay_ms", strconv.Itoa(int(s.DelayMs)), "untyped", strconv.Itoa(s.Untyped))
	for k, n := range s.Keys {
		m["keys_"+shellconn.LocalEchoKeyNames[k]] = strconv.Itoa(n)
	}
	return Event{Src: SrcShell, Kind: "local-echo", Msg: msg, KV: m}
}

// closeMsg is keyed by freeze: a frozen surface keeps its preview and its
// address, a closed one is gone, and which happened is the whole question when
// a tile comes back blank.
var closeMsg = map[bool]string{true: "frozen", false: "closed"}

// BodyRead is one id of a list read answered (rpc.Client.ReadContents),
// spelled as an rpc span's exit record is, since the list's own span names
// no id.
func BodyRead(id string, err error) Event {
	msg, _ := gwerr.EndRecord("body", err)
	return Event{Src: "content", Kind: "read", Msg: msg, KV: kv("id", id)}
}

// TextSave is one document's bytes entering the save queue.
func TextSave(tileID, contentID string, n int) Event {
	return Event{Src: "text", Kind: "save", Msg: strconv.Itoa(n) + " bytes",
		KV: kv("tile", tileID, "content", contentID)}
}

// Nav is one navigation verb; Kind is the direction the frame stack moves.
func Nav(g nav.Gesture) Event {
	e := Event{Src: "nav"}
	door := g.Door.GetId()
	switch g.Kind {
	case nav.GestureDescend:
		e.Kind, e.Msg, e.KV = "push", "descend", kv("pane", g.PaneID, "door", door)
	case nav.GestureEnterLevel:
		e.Kind, e.Msg, e.KV = "push", "enter workspace tile", kv("pane", g.PaneID, "door", door)
	case nav.GestureFollowLink:
		e.Kind, e.Msg, e.KV = "push", "follow link", kv("pane", g.PaneID, "door", door)
	case nav.GestureAscend:
		e.Kind, e.Msg, e.KV = "pop", "ascend "+strconv.Itoa(g.N), kv("pane", g.PaneID)
	case nav.GestureLeaveLevels:
		e.Kind, e.Msg = "pop", "leave "+strconv.Itoa(g.Count)+" levels"
	case nav.GestureLandLevel:
		e.Kind, e.Msg, e.KV = "pop", "land level", kv("pane", g.PaneID, "tile", g.TileID)
	case nav.GestureRestore:
		e.Kind, e.Msg, e.KV = "restore", "restore "+g.Raw, kv("pane", g.PaneID)
	case nav.GestureRestoreFromHistory:
		e.Kind, e.Msg = "restore", "restore session "+g.Raw
	case nav.GestureVisitMoved:
		e.Kind, e.Msg, e.KV = "push", "follow a moved visit", kv("pane", g.PaneID, "tile", g.Door.GetId())
	case nav.GestureReEngage:
		e.Kind, e.Msg, e.KV = "reengage", "re-engage content", kv("pane", g.PaneID, "tile", g.TileID)
	case nav.GestureEngageLeaves:
		e.Kind, e.Msg = "reengage", "engage installed leaves"
	case nav.GestureAdoptLevel:
		e.Kind, e.Msg, e.KV = "restore", "adopt another writer's layout", kv("tile", g.Door.GetId())
	case nav.GestureReconcileLevel:
		e.Kind, e.Msg, e.KV = "restore", "reconcile workspace tile", kv("tile", g.TileID)
	case nav.GestureShowStrip:
		e.Kind, e.Msg, e.KV = "read", "show the + menu's strip", kv("grid", g.GridID)
	default:
		e.Kind, e.Msg = "unknown", "unnamed gesture "+strconv.Itoa(int(g.Kind))
	}
	return e
}

// Focus is a real focus transfer; a press on the pane already focused is not
// one and records nothing.
func Focus(from, to string) Event {
	return Event{Src: "pane", Kind: "focus", Msg: "focus moves", KV: kv("from", from, "pane", to)}
}

// PaneSplit, PaneClose, PaneSwap and PaneZoom are the pane tree's changes,
// client-only state no call shows: pane is the pane the change made or moved,
// from the pane it came from.
func PaneSplit(paneID, fromID string) Event {
	return Event{Src: "pane", Kind: "split", Msg: "pane opens", KV: kv("pane", paneID, "from", fromID)}
}

// PaneClose names every pane one crush closed.
func PaneClose(paneIDs []string) Event {
	return Event{Src: "pane", Kind: "close", Msg: strconv.Itoa(len(paneIDs)) + " closed",
		KV: kv("pane", strings.Join(paneIDs, " "))}
}

func PaneSwap(fromID, toID string) Event {
	return Event{Src: "pane", Kind: "swap", Msg: "panes swap", KV: kv("pane", toID, "from", fromID)}
}

func PaneZoom(paneID string, zoomed bool) Event {
	return Event{Src: "pane", Kind: "zoom", Msg: map[bool]string{true: "zoom", false: "unzoom"}[zoomed], KV: kv("pane", paneID)}
}

// Keyboard is the keyboard's owner the page applied: the kind of surface
// (gesture.OwnerKind's name) and the pane it serves. took is false when its
// element would not take focus yet, and the next draw tries again.
func Keyboard(owner, paneID string, took bool) Event {
	return Event{Src: "dom", Kind: "keyboard", Msg: owner, KV: kv("pane", paneID, "took", strconv.FormatBool(took))}
}

// KeyboardPutBack is a focus that landed on element, a surface that is not
// the owner, with no press behind it, put back on the owner.
func KeyboardPutBack(element, owner, paneID string) Event {
	return Event{Src: "dom", Kind: "keyboard-put-back", Msg: element, KV: kv("owner", owner, "pane", paneID)}
}

// Mods are the modifier keys held at a press.
type Mods struct{ Ctrl, Shift, Alt, Meta bool }

func (m Mods) String() string {
	var held []string
	for _, k := range []struct {
		on   bool
		name string
	}{{m.Ctrl, "ctrl"}, {m.Shift, "shift"}, {m.Alt, "alt"}, {m.Meta, "meta"}} {
		if k.on {
			held = append(held, k.name)
		}
	}
	return strings.Join(held, "+")
}

// Press is a mouse button going down, in the pane under it. forwarded says a
// live view's native layer heard it and relayed it, without the modifiers.
func Press(paneID string, button int, mods Mods, forwarded bool) Event {
	return Event{Src: "gesture", Kind: "press", Msg: buttonName(button),
		KV: kv("pane", paneID, "mods", mods.String(), "via", via(forwarded))}
}

// via is the kv a gesture record carries when a live view relayed it.
func via(relayed bool) string { return map[bool]string{true: "live view"}[relayed] }

// PressDropped is a press that did nothing: held names the gestures armed
// then (gesture.Armed.Held), which own the pointer until their own release,
// or it is empty when the pane the press named is gone.
func PressDropped(paneID string, button int, held string) Event {
	why := "no pane"
	if held != "" {
		why = "armed"
	}
	return Event{Src: "gesture", Kind: "press-dropped", Msg: buttonName(button), KV: kv("pane", paneID, "why", why, "held", held)}
}

// Release is a mouse button coming up. What it became is the drop record's.
func Release(paneID string, button int) Event {
	return Event{Src: "gesture", Kind: "release", Msg: buttonName(button), KV: kv("pane", paneID)}
}

// LateRelease is a release that never came, learned from a report of the
// gesture's own button up (gesture.RecoverRelease): held names the gestures
// armed then, via the surface that reported it.
func LateRelease(paneID, held, via string) Event {
	return Event{Src: "gesture", Kind: "release-late", Msg: via, KV: kv("pane", paneID, "held", held)}
}

// Cancel is Esc letting go of the drag armed in paneID; what it put back is
// gesture.Escape's.
func Cancel(paneID string, relayed bool) Event {
	return Event{Src: "gesture", Kind: "cancel", Msg: "escape", KV: kv("pane", paneID, "via", via(relayed))}
}

// Select is a selection gesture: how (toggle, band, clear), the pane, the grid
// and how many tiles the set holds after it.
func Select(how, paneID, gridID string, n int) Event {
	return Event{Src: "gesture", Kind: "select", Msg: how,
		KV: kv("pane", paneID, "grid", gridID, "n", strconv.Itoa(n))}
}

// SelectClearAll is the menu's Clear selections, which empties every set the
// node holds rather than one grid's, so it names no grid and no count.
func SelectClearAll(paneID string) Event {
	return Event{Src: "gesture", Kind: "select", Msg: "clear all", KV: kv("pane", paneID)}
}

// buttonNames is the table over MouseEvent.button.
var buttonNames = []string{"left", "middle", "right"}

func buttonName(b int) string {
	if b >= 0 && b < len(buttonNames) {
		return buttonNames[b]
	}
	return "button " + strconv.Itoa(b)
}

// DropAt is where a committed release was made and landed: the pane the
// gesture was made in, the grabbed tile, the grid and cell it landed on (Cell
// says there is one), how many tiles it carried, and why a rejection was one
// (dragdrop.WhyRejected).
type DropAt struct {
	Pane, Tile, Grid string
	N                int
	X, Y             int64
	Cell             bool
	Why              string
}

// Drop is a committed release. The ghost's per-move preview records nothing.
func Drop(v dragdrop.DropAction, at DropAt) Event {
	var n, x, y string
	if at.N > 0 {
		n = strconv.Itoa(at.N)
	}
	if at.Cell {
		x, y = strconv.FormatInt(at.X, 10), strconv.FormatInt(at.Y, 10)
	}
	return Event{Src: "drag", Kind: "drop", Msg: dropName(v),
		KV: kv("pane", at.Pane, "tile", at.Tile, "grid", at.Grid, "why", at.Why, "n", n, "x", x, "y", y)}
}

// dropNames is the table over DecideDrop's verdicts.
var dropNames = map[dragdrop.DropAction]string{
	dragdrop.DropNavigate:      "navigate",
	dragdrop.DropNavigateSplit: "navigate in a split",
	dragdrop.DropFromMenu:      "create",
	dragdrop.DropPanEnd:        "pan end",
	dragdrop.DropDelete:        "delete",
	dragdrop.DropRejected:      "rejected",
	dragdrop.DropMove:          "move",
	dragdrop.DropCopy:          "copy",
	dragdrop.DropLink:          "link",
	dragdrop.DropPaste:         "paste",
	dragdrop.DropTemplate:      "template",
	dragdrop.DropReorder:       "reorder",
}

func dropName(v dragdrop.DropAction) string {
	if name, ok := dropNames[v]; ok {
		return name
	}
	return "unnamed verdict " + strconv.Itoa(int(v))
}

// FlushFailed is a trace post the node did not keep. It is a record and never
// a notice: a notice is itself a record, and the two would feed each other.
func FlushFailed(reason string) Event {
	return Event{Src: "trace", Kind: "flush", Msg: "post failed: " + reason}
}
