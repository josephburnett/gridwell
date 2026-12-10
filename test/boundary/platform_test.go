package boundary

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// platformOwner is the one file of the desktop's main and preloads that reads
// the OS. Every other decision takes the platform as an input, so its macOS
// arm runs in a unit test on Linux, where every gate but one runs.
const platformOwner = "apps/desktop/src/main/platform.ts"

func TestDesktopReadsThePlatformAtItsOwner(t *testing.T) {
	root := repoRoot(t)
	found := false
	walkRepo(t, root, func(rel, _ string, data []byte) {
		rel = filepath.ToSlash(rel)
		if !strings.HasPrefix(rel, "apps/desktop/src/") || !bytes.Contains(data, []byte("process.platform")) {
			return
		}
		if rel == platformOwner {
			found = true
			return
		}
		t.Errorf("%s reads process.platform: read PLATFORM from %s and pass it to a decision that takes the platform, so a unit test runs each arm", rel, platformOwner)
	})
	if !found {
		t.Errorf("%s no longer reads process.platform: move the test's owner with it", platformOwner)
	}
}
