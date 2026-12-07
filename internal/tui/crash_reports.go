package tui

import (
	"context"
	"sync"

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

// crashAskState is the one-time question about automatic crash reports:
// the failures since the last start nobody has been asked about, read once
// off the input loop when the home first draws.
type crashAskState struct {
	once    sync.Once
	mu      sync.Mutex
	records []bugreport.FailureRecord
}

// crashAskNow is the newest failure id the home asks about, "" for none.
// The first call starts the read in the background.
func (w *Workspace) crashAskNow() string {
	s := &w.crashAsk
	s.once.Do(func() {
		go func() {
			defer func() { _ = recover() }()
			sender := crashAskParts.sender()
			if sender == nil || !sender.Enabled() {
				return
			}
			pending, err := sender.Pending()
			if err != nil || len(pending) == 0 {
				return
			}
			s.mu.Lock()
			s.records = pending
			s.mu.Unlock()
			w.requestRepaint()
		}()
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) == 0 {
		return ""
	}
	return s.records[len(s.records)-1].ID
}

// chooseCrashReports answers the question: the line goes at once, the
// choice is saved and any report sent off the input loop.
func (w *Workspace) chooseCrashReports(ctx context.Context, choice crashsend.Choice) {
	s := &w.crashAsk
	s.mu.Lock()
	records := s.records
	s.records = nil
	s.mu.Unlock()
	if len(records) == 0 {
		return
	}
	w.requestRepaint()
	run := func(ctx context.Context, send bool) {
		sender := crashAskParts.sender()
		if sender == nil {
			return
		}
		if err := sender.Decide(choice, records, "owner"); err != nil {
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
	if !w.startBackground(ctx, func(ctx context.Context) { run(ctx, true) }) {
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

// crashAskLine is the From-you line while the question is open.
func crashAskLine(id string) string {
	return "Marshal hit a problem last time (" + id + "): send anonymous crash reports? Only Marshal function names, version and OS; never paths, text or code"
}
