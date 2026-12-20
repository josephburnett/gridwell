//go:build windows

package cli

// A Windows child inherits only the handles it is given.
func closeInheritedOnExec() {}
