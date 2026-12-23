//go:build !linux

package tui

// resumeStopped is needed only where the sandbox is a process of its own.
func resumeStopped(tty, group int) func() { return func() {} }
