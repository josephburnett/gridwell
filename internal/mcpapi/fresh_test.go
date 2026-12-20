package mcpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/internal/subscription"
)

// capturing is a node whose one open screen "desk" holds n/5 live and
// answers a capture with answer, or err.
type capturing struct {
	screens
	answer string
	err    error
	asked  *[]string
}

func (c capturing) Command(_ context.Context, session, kind string, args []byte) (subscription.Answer, error) {
	var a sight.CaptureArgs
	_ = json.Unmarshal(args, &a)
	*c.asked = append(*c.asked, session+" "+kind+" "+a.Tile)
	return subscription.Answer{Verdict: c.answer}, c.err
}

func holdingLive(id string, open bool) subscription.Session {
	return subscription.Session{ID: id, Open: open, View: &pb.SetViewRequest{
		Panes: []*pb.ViewPane{{Id: "p0", GridId: "n/1", ContentId: "n/5", LiveTileId: "n/5", LiveGridId: "n/1"}}}}
}

// An agent's read of a tile some screen holds live asks that screen for one
// capture, and says what the preview read is: that screen's now, unchanged,
// or the stored one and why. A tile no open screen holds live asks nothing.
func TestAReadOfALiveTileAsksItsScreenForACapture(t *testing.T) {
	for _, c := range []struct {
		name     string
		sessions []subscription.Session
		ids      []string
		answer   string
		err      error
		asked    string
		says     string
	}{
		{"live", []subscription.Session{holdingLive("desk", true)}, []string{"n/5"}, "ok", nil, "desk capture n/5", "captured as it shows it now"},
		{"through a link", []subscription.Session{holdingLive("desk", true)}, []string{"n/5", "n/8"}, sight.CaptureUnchanged, nil, "desk capture n/5", "unchanged"},
		{"gone", []subscription.Session{holdingLive("desk", true)}, []string{"n/5"}, "", subscription.ErrScreenGone, "desk capture n/5", "went away"},
		{"slow", []subscription.Session{holdingLive("desk", true)}, []string{"n/5"}, "", context.DeadlineExceeded, "desk capture n/5", "did not answer within " + freshWait.String() + ": the stored preview"},
		{"away", []subscription.Session{holdingLive("desk", false)}, []string{"n/5"}, "ok", nil, "", ""},
		{"not live", []subscription.Session{open("desk", 1)}, []string{"n/5"}, "ok", nil, "", ""},
	} {
		var asked []string
		d := &toolset{screens: capturing{screens: screens{all: c.sessions}, answer: c.answer, err: c.err, asked: &asked}}
		says := d.fresh(context.Background(), c.ids...)
		if got := strings.Join(asked, ","); got != c.asked {
			t.Errorf("%s: asked %q, want %q", c.name, got, c.asked)
		}
		if c.says == "" && says != "" || !strings.Contains(says, c.says) {
			t.Errorf("%s: says %q, want %q", c.name, says, c.says)
		}
	}
}
