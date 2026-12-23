package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

// A worker prints 1 GiB. What is kept stays small, and a viewer that reads along
// and one that comes late both know of every line, shown or skipped.
func TestWorkerThatPrintsAGigabyte(t *testing.T) {
	if testing.Short() {
		t.Skip("prints 1 GiB")
	}
	r, record := outputRuntime(t)
	l := r.workerOutput(record.AttemptID, true)
	l.open()
	g := nativeRecorder(l)
	op := control.ReadWorkerOutput{Worker: control.Ref(record.ID), Attempt: control.Ref(record.AttemptID)}

	const width, perWrite, writes = 1 << 10, 64, 1 << 14
	const total = perWrite * writes
	lines := []byte(strings.Repeat(strings.Repeat("x", width-1)+"\n", perWrite))
	type seen struct{ lines, skipped uint64 }
	read := func() (s seen) {
		op := op
		for {
			page, err := r.ReadWorkerOutput(t.Context(), op)
			if err != nil {
				t.Error(err)
				return s
			}
			s.lines, s.skipped, op.After = s.lines+uint64(len(page.Lines)), s.skipped+page.Skipped, page.Next
			if page.Ended {
				return s
			}
		}
	}
	along := make(chan seen, 1)
	go func() { along <- read() }()
	for range writes {
		g.write("stdout", lines)
		l.mu.Lock()
		kept := l.size
		l.mu.Unlock()
		if kept > workerlog.ViewLimit+maskedLineMax {
			t.Errorf("%d bytes are kept", kept)
			break
		}
	}
	g.end(nil)
	exit := 0
	l.end(true, &exit)
	for name, s := range map[string]seen{"along": <-along, "late": read()} {
		if s.lines+s.skipped != total || s.lines == 0 {
			t.Errorf("the viewer %s: %d lines and %d skipped of %d", name, s.lines, s.skipped, total)
		}
	}
}
