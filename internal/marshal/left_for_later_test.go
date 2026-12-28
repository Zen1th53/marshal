package marshal

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// Not now to a new branch is no failure in any window: not at the end of the order, and not in Logs
// and Activity.
func TestNotNowIsNoFailure(t *testing.T) {
	w := keptAsTree(t)
	window := w.r.needsOfWeb().Work
	var last web.WorkEvent
	for e := range window.Build(t.Context(), web.Task{Title: "more goods", Do: "Say hello in stock/index.js"}, web.WorkWith{}) {
		if e.Kind == web.WorkAsked && !e.Question.Withdrawn {
			for _, c := range e.Question.Choices {
				if c.Label == "Not now" {
					if err := window.AnswerJob(e.Job, e.Question.ID, c.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		last = e
	}
	if last.Kind != web.WorkFailed || !last.Left || !strings.Contains(last.Text, "nothing was started") {
		t.Errorf("it ended with %+v", last)
	}
	lines, err := w.r.needsOfWeb().Logs.LastLines(20)
	if err != nil {
		t.Fatal(err)
	}
	said := ""
	for _, l := range lines {
		said += l.Text + "\n"
	}
	if !strings.Contains(said, "Build of “more goods” was left for later.") || strings.Contains(said, "failed") {
		t.Errorf("the log says %s", said)
	}
	if e := (work.Event{Kind: work.Failed, Text: notNow}); toWebWorkEvent(e).Left || !strings.HasPrefix(endOfWork(e), "failed: ") {
		t.Error("a question that nobody answered counts as a Not now")
	}
}

// The page hears whether the branch would build after an Accept: with the connection where there is one.
func TestPageHearsWhatWouldNotBuild(t *testing.T) {
	broken, fine := &work.Built{State: work.CheckFailed}, &work.Built{State: work.CheckPassed}
	for name, c := range map[string]struct {
		run  work.Run
		want bool
	}{
		"not compiled":                 {work.Run{}, false},
		"it builds":                    {work.Run{Builds: fine}, false},
		"alone it does not":            {work.Run{Builds: broken}, true},
		"the connection repairs it":    {work.Run{Builds: broken, Connected: &work.Connected{Built: work.CheckPassed}}, false},
		"the connection breaks it":     {work.Run{Builds: fine, Connected: &work.Connected{Built: work.CheckFailed}}, true},
		"it could not be connected":    {work.Run{Builds: broken, Connected: &work.Connected{Failed: "The engine ended."}}, true},
		"connected and not compilable": {work.Run{Connected: &work.Connected{Built: work.CheckNotRun}}, false},
	} {
		if got := wouldNotBuild(c.run); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
