package gesture

// Surface is what a content descent shows in the pane a press hit.
type Surface int

const (
	// SurfaceFace is a frozen preview: a shell or url descent with no live
	// surface, or a descent whose row has not landed.
	SurfaceFace Surface = iota
	SurfaceRawText
	SurfaceRendered
	SurfaceShell
	SurfaceURL
)

// Landing is what a left press does once the canvas, rather than the
// surface's own element, received it inside a content descent. That happens
// when the surface was not there to take it: the textarea and the rendered
// view live only over the focused pane, and an open menu parks every live
// surface. Pane focus has already followed the press; the landing is the rest
// of the click, so no press is focus-only.
type Landing int

const (
	// LandPane: nothing in the pane takes a click; the press moved pane
	// focus, and with it the keyboard's owner (Keyboard).
	LandPane Landing = iota
	// LandCaret puts the textarea's caret where the painted text was hit.
	LandCaret
	// LandElement clicks the rendered element under the point: a task
	// checkbox or a link.
	LandElement
	// LandAscend is the raw-text edge press, which ascends as it does on the
	// focused pane's textarea.
	LandAscend
)

// Land decides it. inText is the point inside the text inner box. A url view
// the canvas received a press for was parked, and its page never saw the
// press, so the press lands on the pane alone.
func Land(s Surface, inText bool) Landing {
	switch s {
	case SurfaceRawText:
		if inText {
			return LandCaret
		}
		return LandAscend
	case SurfaceRendered:
		if inText {
			return LandElement
		}
	}
	return LandPane
}

// TextPress is what an overlay over a text descent, the raw editor, the
// rendered view or the file view, does with a press: hand it to the canvas,
// whose RoutePress decides it as it does a finger's; keep it for the caret, a
// selection, a link or a checkbox; or, at the edge, where the pane has no
// margin left to click, keep it and ascend.
type TextPress int

const (
	TextPressCanvas TextPress = iota
	TextPressKeep
	TextPressAscend
)

// ClaimTextPress decides it. content is the focused pane descended into a
// content tile, inText the point inside its text inner box.
func ClaimTextPress(button int, content, inText bool) TextPress {
	switch {
	case button != 0:
		return TextPressCanvas
	case content && !inText:
		return TextPressAscend
	}
	return TextPressKeep
}

// PressStartsGesture reports whether a press starts its gesture as well as the
// pane focus every press moves: not on a layout a transition is still moving.
func PressStartsGesture(transitioning bool) bool { return !transitioning }
