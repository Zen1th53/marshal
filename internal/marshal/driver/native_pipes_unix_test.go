//go:build linux || darwin

package driver

import (
	"strings"
	"testing"
	"time"
)

func TestNativeExitIsBoundedWhenChildInheritsOutputPipes(t *testing.T) {
	n := Native{Provider: "test", Binary: "/bin/sh", Parse: parseNone, Args: func(Request) []string {
		return []string{"-c", "echo provider-output; sleep 60 & exit 0"}
	}}
	task, worktree := newTask(t)
	h, err := n.Launch(t.Context(), Request{Task: task, Worktree: worktree, Brief: "Check provider output"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("provider completion waited for its child's output pipes")
	}
	record, _, finished := h.Outcome()
	if !finished || record.ExitCode != 0 || !strings.Contains(record.Output, "provider-output") {
		t.Fatalf("lost provider exit or output: %+v, finished=%t", record, finished)
	}
}
