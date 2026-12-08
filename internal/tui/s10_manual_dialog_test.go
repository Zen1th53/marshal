package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/tui/board/model"
)

const s10TrustFrame = ` Accessing workspace:
 /work/pe
 Quick safety check: Is this a project
 you created or one you trust? (Like
 your own code, a well-known open
 source project, or work from your
 team). If not, take a moment to
 review what's in this folder first.
 Claude Code'll be able to read, edit,
 and execute files here.
 Security guide

 ❯ No, exit
   Yes, I trust this folder

 Enter to confirm · Esc to cancel
`

const s10IdleFrame = `╭────────────────────╮
│ >                  │
╰────────────────────╯
`

func TestProviderDialogOpenOnlyForTheTrustPrompt(t *testing.T) {
	if !providerDialogOpen(s10TrustFrame) {
		t.Fatal("the trust prompt was not seen as a dialog")
	}
	if providerDialogOpen(s10IdleFrame) {
		t.Fatal("an idle prompt was seen as a dialog")
	}
	if providerDialogOpen("We discussed: do you trust this folder?\n> hello\n") {
		t.Fatal("scrollback that mentions trust held the chat")
	}
}

// dialogAfterIdle shows an idle prompt to the first looks and the trust
// dialog from the look right before the paste on.
type dialogAfterIdle struct {
	mu       sync.Mutex
	captures int
	pasted   bool
}

func (f *dialogAfterIdle) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch args[0] {
	case "display-message":
		return []byte("%7 0 0\n"), nil
	case "capture-pane":
		f.captures++
		// look 1 and 2 are chatIdleFrame's pair, 3 its plain frame.
		if f.captures <= 3 {
			return []byte(s10IdleFrame), nil
		}
		return []byte(s10TrustFrame), nil
	case "paste-buffer":
		f.pasted = true
	}
	return nil, nil
}

func TestNothingIsTypedWhenADialogAppearsBeforeThePaste(t *testing.T) {
	old := saySettle
	saySettle = time.Millisecond
	defer func() { saySettle = old }()
	w := emptyBoardWorkspace(t)
	defer w.Close()
	f := &dialogAfterIdle{}
	w.chatRun = f.run
	_, err := w.typeIntoChatStrict(context.Background(), "%7", "orient yourself")
	if !errors.Is(err, errChatBusy) {
		t.Fatalf("err = %v, want errChatBusy", err)
	}
	if f.pasted {
		t.Fatal("text was pasted into the provider's trust dialog")
	}
}

func TestManualReviewingCountsOnlyRunningReviews(t *testing.T) {
	b := model.Board{Tasks: []model.TaskRow{
		{ID: "slugify", State: model.TaskReview},
		{ID: "make-filename", State: model.TaskReview},
	}}
	if n := boardWorkCounts(b).Reviewing; n != 2 {
		t.Fatalf("outside Manual every task in review counts: %d", n)
	}
	b.ManualReviewing = map[string]bool{}
	if n := boardWorkCounts(b).Reviewing; n != 0 {
		t.Fatalf("built tasks awaiting merge counted as reviewing: %d", n)
	}
	b.ManualReviewing["make-filename"] = true
	if n := boardWorkCounts(b).Reviewing; n != 1 {
		t.Fatalf("reviewing = %d, want 1", n)
	}
	if got := boardWorkCounts(b).WorkCounts(); !strings.Contains(got, "1 reviewing") {
		t.Fatal(got)
	}
}
