//go:build unix

package cli

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// A descriptor the node's parent left open, as Electron leaves its Local
// Storage lock, never reaches a process the node starts, since a tmux server
// started from the node outlives it and would hold it forever.
func TestInheritedDescriptorsStayHome(t *testing.T) {
	fd, err := syscall.Open(filepath.Join(t.TempDir(), "LOCK"), syscall.O_CREAT|syscall.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	probe := fmt.Sprintf("test -e /dev/fd/%d", fd)
	if err := exec.Command("sh", "-c", probe).Run(); err != nil {
		t.Fatalf("the probe does not see a descriptor opened without close-on-exec (%v), so it proves nothing", err)
	}

	closeInheritedOnExec()

	if err := exec.Command("sh", "-c", probe).Run(); err == nil {
		t.Errorf("descriptor %d reached a child after closeInheritedOnExec", fd)
	}
}
