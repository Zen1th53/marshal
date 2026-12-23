package tui

import (
	"context"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// crashAskParts are the automatic crash report effects; tests replace them.
var crashAskParts = struct {
	sender func() *crashsend.Sender
}{
	sender: func() *crashsend.Sender {
		dir, err := bugreport.Dir()
		if err != nil {
			return nil
		}
		return crashsend.New(dir, BuildVersion)
	},
}

// crashAskState is the one-time question about automatic crash reports,
// asked as a From-you card (crashDecision, always or never): the failures
// since the last start nobody has been asked about, read once off the input
// loop when the Board first draws. Nothing is sent before the answer.
type crashAskState struct {
	once    sync.Once
	mu      sync.Mutex
	records []bugreport.FailureRecord
	// answers counts the beginnings and ends of an answer, so it is odd while a
	// choice is being saved. What was read across one is out of date.
	answers uint64
}

// crashAskNow is the newest failure id the card asks about, "" for none.
// The first call starts the read in the background.
func (w *Workspace) crashAskNow() string {
	s := &w.crashAsk
	s.once.Do(func() {
		sender := crashAskParts.sender
		go func() {
			defer func() { _ = recover() }()
			w.readCrashQuestion(sender())
		}()
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) == 0 {
		return ""
	}
	return s.records[len(s.records)-1].ID
}

func (w *Workspace) readCrashQuestion(sender *crashsend.Sender) {
	if sender == nil || !sender.Enabled() {
		return
	}
	s := &w.crashAsk
	s.mu.Lock()
	before := s.answers
	s.mu.Unlock()
	pending, err := sender.PendingForProject(w.providerRoot())
	if err != nil {
		return
	}
	s.mu.Lock()
	if before%2 != 0 || s.answers != before {
		s.mu.Unlock()
		return
	}
	changed := len(s.records) != len(pending)
	s.records = pending
	s.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

const crashQuestionEvery = 20 * time.Second

// followCrashQuestion looks for new failures in a host. It runs longer than the
// windows whose failures it asks about.
func (w *Workspace) followCrashQuestion(ctx context.Context) {
	tick := time.NewTicker(crashQuestionEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			w.readCrashQuestion(crashAskParts.sender())
		}
	}
}

// chooseCrashReports answers the question: the line goes at once, the
// choice is saved and any report sent off the input loop.
func (w *Workspace) chooseCrashReports(ctx context.Context, choice crashsend.Choice) {
	s := &w.crashAsk
	s.mu.Lock()
	records := s.records
	if len(records) == 0 {
		s.mu.Unlock()
		return
	}
	s.records = nil
	s.answers++
	s.mu.Unlock()
	w.requestRepaint()
	saved := func() {
		s.mu.Lock()
		s.answers++
		s.mu.Unlock()
	}
	run := func(ctx context.Context, send bool) {
		sender := crashAskParts.sender()
		if sender == nil {
			saved()
			return
		}
		err := sender.Decide(choice, records, "owner")
		saved()
		if err != nil {
			w.memoryAnswer("Could not save the crash report choice: "+err.Error(), true)
			w.requestRepaint()
			return
		}
		w.RecordActivity(crashsend.Outcome(choice))
		w.memoryAnswer(crashsend.Outcome(choice), false)
		if send && (choice == crashsend.ChoiceAlways || choice == crashsend.ChoiceOnce) {
			sender.Flush(ctx)
		}
		w.requestRepaint()
	}
	// The answer of an attached window comes with the context of its command,
	// which ends with this call; the report is still to be sent then.
	if !w.startBackground(context.WithoutCancel(ctx), func(ctx context.Context) { run(ctx, true) }) {
		// Closing: the choice is saved; the queue is sent at the next start.
		run(ctx, false)
	}
}

// crashReportsChosen closes the open question once the preference was set
// another way (/marshal settings or the Web Board): always or never answers
// it, ask leaves it open.
func (w *Workspace) crashReportsChosen(value string) {
	if value == settingscatalog.CrashReportsAsk {
		return
	}
	s := &w.crashAsk
	s.mu.Lock()
	records := s.records
	s.records = nil
	s.answers += 2 // begun and ended: a reading from before it is out of date
	s.mu.Unlock()
	if len(records) == 0 {
		return
	}
	if sender := crashAskParts.sender(); sender != nil && value == settingscatalog.CrashReportsAlways {
		run := func(ctx context.Context) {
			_, _ = sender.Catchup()
			sender.Flush(ctx)
		}
		_ = w.startBackground(context.Background(), run)
	}
	w.requestRepaint()
}
