package tui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// A tasks stage started from the Marshal chat that fails after the chat
// call stopped waiting used to leave no trace the owner could find: the
// chat had been told it "still runs". The failure now reaches the Activity,
// the error log and the Marshal chat with its reason.
func TestManualChatStageLateFailureReachesChatAndLog(t *testing.T) {
	w := emptyBoardWorkspace(t)
	tells := make(chan string, 4)
	w.draftTell = func(s string) { tells <- s }
	release := make(chan struct{})
	reason := errors.New(`invalid architecture part "todo JSON persistence" in task "persist"`)
	reply, done, err := w.runManualChatStage(context.Background(), "tasks", func(context.Context) (string, error) {
		<-release
		return "", reason
	}, 10*time.Millisecond)
	if done || err != nil || reply != "" {
		t.Fatalf("the stage should still run: %q %v %v", reply, done, err)
	}
	close(release)
	var told string
	select {
	case told = <-tells:
	case <-time.After(5 * time.Second):
	}
	if !strings.Contains(told, "MARSHAL tasks stopped") || !strings.Contains(told, "todo JSON persistence") {
		t.Fatalf("the Marshal chat was not told why: %q", told)
	}
	data, _ := os.ReadFile(statepath.Path(w.providerRoot(), tuiErrorLog...))
	if !strings.Contains(string(data), "todo JSON persistence") {
		t.Fatalf("the error log has no line for the failure: %q", data)
	}
	found := false
	for _, n := range w.noteList() {
		found = found || strings.Contains(n.Text, "MARSHAL tasks stopped")
	}
	if !found {
		t.Fatal("the Activity has no line for the failure")
	}
}
