//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The host keeps the first 128 KiB of a reply. The Console shows that beginning
// and says that the rest was left out.
func TestReplyThatTheHostShortenedSaysSo(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	kept := "The beginning. " + strings.Repeat("word ", (128<<10)/5-3)
	w, _, log := timedConversation(t, "shortened-reply",
		control.JournalRecord{Turn: "m1", State: "running", Text: "one", At: start},
		control.JournalRecord{Turn: "m1", Kind: "text", Message: "a", Text: control.Text(kept), Shortened: true, At: start.Add(time.Second)},
		control.JournalRecord{Turn: "m1", Kind: "result", At: start.Add(2 * time.Second)})
	c := w.newConsoleThread()
	chatWaitFor(t, "the reply", func() bool { return log.place().Seq == 3 })
	shown := consoleThreadText(c, 200, 1000)
	if !strings.Contains(shown, "The beginning.") {
		t.Fatalf("the reply is not shown: %.300q", shown)
	}
	page := openWebThreadPage(t, w)
	page.wait("the cut after the reply", func(thread *webboard.Thread) bool {
		if thread == nil || len(thread.Turns) == 0 || len(thread.Turns[0].Blocks) == 0 {
			return false
		}
		text := thread.Turns[0].Blocks[0].Text
		return strings.HasPrefix(text, "The beginning.") && strings.Contains(text, "Reply truncated here") && strings.Contains(text, "conversation history")
	})
	if !strings.Contains(shown, "truncated") {
		t.Error("nothing says that the end of the reply is missing")
	}
}
