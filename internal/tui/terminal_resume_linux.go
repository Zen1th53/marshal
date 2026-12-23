package tui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// programStopLook is how often a program with the terminal is looked at.
const programStopLook = 300 * time.Millisecond

// resumeStopped brings back a program that Ctrl+Z stopped inside a sandbox. The
// sandbox around it may go on running, so waiting for that one says nothing.
// It ends with the returned function.
func resumeStopped(tty, group int) func() {
	done := make(chan struct{})
	var over sync.WaitGroup
	over.Go(func() {
		tick := time.NewTicker(programStopLook)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if groupStopped(group) {
					inForeground(tty, group)
					_ = syscall.Kill(-group, syscall.SIGCONT)
				}
			}
		}
	})
	return func() {
		close(done)
		over.Wait()
	}
}

// groupStopped reports whether a process of the group is stopped.
func groupStopped(group int) bool {
	files, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		// "pid (name) state parent group ...", and the name may hold anything.
		text := string(data)
		fields := strings.Fields(text[strings.LastIndexByte(text, ')')+1:])
		if len(fields) > 2 && fields[0] == "T" && fields[2] == strconv.Itoa(group) {
			return true
		}
	}
	return false
}
