package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/josephburnett/gridwell/client/sight"
	"github.com/josephburnett/gridwell/internal/subscription"
)

// freshWait bounds how long read_tiles waits for the screen holding a tile
// live to capture it: a capture and its write take well under a second, and
// an agent's read is not held longer than a few by a screen that is busy or
// asleep.
const freshWait = 3 * time.Second

// fresh asks the screen holding one of ids live, if one does, for one
// capture of what it shows now (sight.Capture), so the preview read after it
// is that screen's, and answers what the preview read is; "" when no screen
// holds it live, so the stored preview is the tile's own.
func (d *toolset) fresh(ctx context.Context, ids ...string) string {
	if d.screens == nil {
		return ""
	}
	for _, s := range d.screens.Sessions() {
		if !s.Open {
			continue
		}
		for _, p := range s.View.GetPanes() {
			if t := p.GetLiveTileId(); t != "" && slices.Contains(ids, t) {
				return d.freshOn(ctx, s.ID, t)
			}
		}
	}
	return ""
}

func (d *toolset) freshOn(ctx context.Context, session, tile string) string {
	args, err := json.Marshal(sight.CaptureArgs{Tile: tile})
	if err != nil {
		return err.Error()
	}
	ctx, cancel := context.WithTimeout(ctx, freshWait)
	defer cancel()
	a, err := d.screens.Command(ctx, session, sight.Capture, args)
	stored := "the stored preview, which can be older than what that screen shows"
	switch {
	case errors.Is(err, subscription.ErrScreenGone):
		return fmt.Sprintf("live on screen %s, which went away before it answered: %s", session, stored)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("live on screen %s, which did not answer within %s: %s", session, freshWait, stored)
	case err != nil:
		return fmt.Sprintf("live on screen %s, which was not asked (%v): %s", session, err, stored)
	case a.Verdict == "ok":
		return fmt.Sprintf("live on screen %s: captured as it shows it now", session)
	case a.Verdict == sight.CaptureUnchanged:
		return fmt.Sprintf("live on screen %s: unchanged since its preview was written", session)
	}
	return fmt.Sprintf("live on screen %s, which could not capture it (%s): %s", session, a.Verdict, stored)
}
