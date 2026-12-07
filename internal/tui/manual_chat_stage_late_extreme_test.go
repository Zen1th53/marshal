//go:build !governed

package tui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// In the default edition's Manual mode a chat stage that fails after the
// chat call stopped waiting reports to the Activity and the error log, and
// types nothing into the owner's chat (the free Manual chat gets no
// runtime-initiated turn).
func TestManualChatStageLateFailureStaysOutOfTheFreeChat(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-manual-stage-late")
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	tells := make(chan string, 4)
	w.draftTell = func(s string) { tells <- s }
	release := make(chan struct{})
	reason := errors.New(`invalid architecture part "late part" in task "persist"`)
	finished := make(chan struct{})
	_, done, err := w.runManualChatStage(context.Background(), "tasks", func(context.Context) (string, error) {
		<-release
		defer close(finished)
		return "", reason
	}, 10*time.Millisecond)
	if done || err != nil {
		t.Fatalf("the stage should still run: %v %v", done, err)
	}
	close(release)
	<-finished
	// The Activity line, the error log and any chat notice are written in
	// that order: wait for the log, then look for the rest.
	logPath := statepath.Path(w.providerRoot(), tuiErrorLog...)
	deadline := time.Now().Add(5 * time.Second)
	var data []byte
	for time.Now().Before(deadline) {
		data, _ = os.ReadFile(logPath)
		if strings.Contains(string(data), "late part") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(string(data), "late part") {
		t.Fatalf("the error log has no line for the failure: %q", data)
	}
	found := false
	for _, n := range w.noteList() {
		found = found || strings.Contains(n.Text, "MARSHAL tasks stopped")
	}
	if !found {
		t.Fatal("the Activity has no line for the late failure")
	}
	orderWaitFor(t, "the task failure on the Board", func() bool {
		return strings.Contains(orderLastOutput(w), "late part")
	})
	select {
	case told := <-tells:
		t.Fatalf("a late failure was typed into the free Manual chat: %q", told)
	case <-time.After(100 * time.Millisecond):
	}
}
