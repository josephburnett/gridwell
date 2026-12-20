//go:build unix

package cli

import (
	"os"
	"strconv"
	"syscall"
)

// closeInheritedOnExec marks every descriptor above stderr close-on-exec, so
// what the node's parent left open, Electron's Local Storage lock and its
// pipes to a test runner among them, reaches no process the node starts: a
// tmux server outlives the node and would hold them until it exits.
func closeInheritedOnExec() {
	names, err := os.ReadDir("/dev/fd")
	if err != nil {
		return
	}
	for _, n := range names {
		if fd, err := strconv.Atoi(n.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
}
