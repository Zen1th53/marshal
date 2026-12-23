package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/boardevents"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/events"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// An Activity line stays short, and its detail holds what the line leaves out.
func TestActivityDetailHoldsTheRest(t *testing.T) {
	long := strings.Repeat("word ", 120) + "last"
	e, ok := activityEvent(boardmodel.ActivityLine{Type: events.EventTypeMarshalTaskReturned, TaskID: "T1", Detail: long + "\nsecond line"})
	if !ok || strings.Contains(e.Text, "last") || e.Detail != long+"\nsecond line" {
		t.Fatalf("run event %q, detail %q", e.Text, e.Detail)
	}
	if e, _ = activityEvent(boardmodel.ActivityLine{Type: events.EventTypeMarshalTaskReturned, TaskID: "T1", Detail: "short"}); e.Detail != "" {
		t.Fatalf("a whole line repeats itself: %q", e.Detail)
	}
	shown, rest := noteActivityParts("Done.\nWhy it took long\n- one\n- two\n- three\n- four")
	if shown != "Done.\n- one\n- two\n- three" || rest != "Why it took long\n- four" {
		t.Fatalf("note %q, rest %q", shown, rest)
	}
	if kind, _ := noteKind(foldedNote{Text: "Build finished: order-1. The architecture was not checked."}); kind != "build" {
		t.Fatalf("a build's result is listed under %q", kind)
	}
}

// The failure of a chat ends with its next good answer, not with a bad one.
func TestChatFailureEndsWhenTheChatWentOn(t *testing.T) {
	w := emptyBoardWorkspace(t)
	openQuietChat(w, "codex")
	w.applyChatEvent(chattransport.Event{Kind: chattransport.EventExit, IsError: true, Text: "exit 71"})
	w.applyChatEvent(chattransport.Event{Kind: chattransport.EventResult, IsError: true, Text: "still down"})
	if w.faultsToCarry().Chat == "" {
		t.Fatal("the failure went before the chat answered")
	}
	w.applyChatEvent(chattransport.Event{Kind: chattransport.EventResult})
	if left := w.faultsToCarry().Chat; left != "" || w.plannerPaneError() != "" {
		t.Fatalf("the chat went on, its failure stayed: %q", left)
	}
}

// A disk that stands still does not hold the caller of the feed, and closing
// the window waits for its lines, in their order.
func TestChatFeedDoesNotHoldTheScreen(t *testing.T) {
	root, free := t.TempDir(), make(chan struct{})
	if err := os.MkdirAll(filepath.Dir(boardevents.Path(root)), 0o700); err != nil {
		t.Fatal(err)
	}
	var q chatFeedWriter
	q.add(func() { <-free })
	for _, text := range []string{"one", "two", "three"} {
		q.add(func() { _ = boardevents.Append(root, text, time.Now()) })
	}
	close(free)
	q.stop()
	q.add(func() { _ = boardevents.Append(root, "four", time.Now()) })
	got, err := boardevents.Since(root, 0)
	var texts []string
	for _, e := range got {
		texts = append(texts, e.Text)
	}
	if err != nil || strings.Join(texts, " ") != "one two three four" {
		t.Fatalf("feed %q, %v", texts, err)
	}
}
