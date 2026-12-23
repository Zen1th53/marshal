package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// The card of a Manual step at its provider's limit offers what is possible:
// a move only when something else can take the step, a time only when the
// provider named one.
func TestCardOfAStepAtItsLimit(t *testing.T) {
	now := time.Date(2026, 5, 4, 9, 0, 0, 0, time.Local)
	reset := now.Add(90 * time.Minute)
	for name, tc := range map[string]struct {
		ask    marshal.LimitAsk
		title  string
		keys   string
		labels []string
		says   []string
		not    string
	}{
		"another provider and a reset": {
			marshal.LimitAsk{ID: "1", Stage: "build", From: "codex", To: "claude", ResetAt: reset},
			"Codex has no limit left", "ywx", []string{"Move to Claude", "Wait for the reset at 10:30", "Stop"},
			[]string{"The build of T1 stopped. Marshal moved nothing.", "Move: only the build of T1 goes to Claude.", "starts again on Codex after the reset"}, "No other provider",
		},
		"no reset time": {
			marshal.LimitAsk{ID: "2", Stage: "review", From: "codex", To: "claude"},
			"Codex has no limit left", "ywx", []string{"Move to Claude", "Wait", "Stop"},
			[]string{"The review of T1 stopped.", "Codex named no reset time, so start the review of T1 again when you want."}, "Reset",
		},
		"nothing else can take it": {
			marshal.LimitAsk{ID: "3", Stage: "build", From: "codex", ResetAt: reset},
			"Codex has no limit left", "wx", []string{"Wait for the reset at 10:30", "Stop"},
			[]string{"No other provider that is turned on can take it now."}, "Move:",
		},
		"another model of the same provider": {
			marshal.LimitAsk{ID: "4", Stage: "check", From: "agy", FromModel: "model-a", To: "agy", ToModel: "model-b"},
			"Antigravity has no limit left for model-a", "ywx", []string{"Move to model-b on Antigravity", "Wait", "Stop"},
			[]string{"The final check stopped.", "only the final check goes to model-b on Antigravity"}, "No other provider",
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := workerLimitDecision(limitQuestion{run: "RUN-1", task: "T1", ask: tc.ask}, now)
			keys, labels := "", []string{}
			for _, a := range d.card.Actions {
				keys, labels = keys+a.Key, append(labels, a.Label)
			}
			if d.card.Title != tc.title || keys != tc.keys || strings.Join(labels, "|") != strings.Join(tc.labels, "|") {
				t.Errorf("the card: %q, keys %q, %q", d.card.Title, keys, labels)
			}
			text := d.card.Summary + "\n" + d.card.ChangedNote
			for _, line := range d.card.Lines {
				text += "\n" + line.Label + " " + line.Text
			}
			for _, want := range tc.says {
				if !strings.Contains(text, want) {
					t.Errorf("it does not say %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, tc.not) {
				t.Errorf("it says %q:\n%s", tc.not, text)
			}
			if !strings.Contains(text, "Work done so far is kept.") || !strings.Contains(d.key, tc.ask.ID) {
				t.Errorf("key %q:\n%s", d.key, text)
			}
			for _, a := range d.card.Actions {
				if workerLimitChoice(a.Key) == "" {
					t.Errorf("the key %q does nothing", a.Key)
				}
			}
		})
	}
}

// A step whose owner chose to wait starts once, a little after the reset, also
// when Marshal was started again in between.
func TestWaitingStepStartsOnceAfterTheReset(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-limit-wait", false)
	enableManualPlanningForTest(t, w)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	reset := time.Now().Add(-time.Hour)
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Verifying, Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "one", State: marshal.Merged}},
		LimitAsk: &marshal.LimitAsk{ID: "limit-ask-1", Stage: "check", From: "codex", ResetAt: reset, Answer: marshal.LimitWait}}
	const id = "RUN-waits"
	if _, err := rt.Store().SetMarshalRun(t.Context(), rt.ProjectID(), id, run, 0); err != nil {
		t.Fatal(err)
	}
	panel := newMarshalPanel(id, "codex", run, "")
	waits := func() bool {
		t.Helper()
		record, err := rt.Store().GetMarshalRun(t.Context(), rt.ProjectID(), id)
		if err != nil {
			t.Fatal(err)
		}
		return record.Value.LimitAsk != nil
	}
	const released = "The limit of Codex was due back: the final check starts again."
	w.startLimitWaits(panel, reset.Add(limitWaitGrace-time.Second))
	w.startLimitWaits(panel, reset.Add(limitWaitGrace))
	w.startLimitWaits(panel, reset.Add(limitWaitGrace))
	chatWaitFor(t, "the question to close", func() bool { return !waits() })
	chatWaitFor(t, "the line in Activity", func() bool { return strings.Contains(lastShown(w), released) })

	// The next start still shows the old panel for a moment. The question is
	// closed, so nothing starts a second time.
	s := w.v2CardState()
	s.mu.Lock()
	s.limitResumed = nil
	s.mu.Unlock()
	w.startLimitWaits(panel, time.Now())
	w.commandWG.Wait()
	if shown := lastShown(w); strings.Contains(shown, model.ErrUnauthorized.Error()) {
		t.Errorf("the step's own authority was refused:\n%s", shown)
	}
	if got := strings.Count(lastShown(w), released); got != 1 {
		t.Errorf("it started %d times:\n%s", got, lastShown(w))
	}
}

func lastShown(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.LastOutput
}

// The owner's Stop takes back every answer "wait": nothing starts after the
// reset, also not in a Marshal that was started again, and the card asks again.
// Only a new answer lets the step start.
func TestStopTakesBackTheWaitForAReset(t *testing.T) {
	const id, waits, moves = "RUN-waits", "limit-ask-waits", "limit-ask-moves"
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	reset := time.Now().Add(-time.Hour)
	ask := func(id, stage, answer string) *marshal.LimitAsk {
		return &marshal.LimitAsk{ID: id, Stage: stage, From: "codex", To: "claude", ResetAt: reset, Answer: answer}
	}
	w, rt := realControlWorkspace(t, "SESSION-limit-stop", false)
	enableManualPlanningForTest(t, w)
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Dispatching, Settings: settings,
		LimitAsk: ask(waits+"-check", "check", marshal.LimitWait),
		Tasks: []marshal.Task{
			{PlanTaskID: "one", Worker: "codex", State: marshal.Queued, LimitAsk: ask(waits, "build", marshal.LimitWait)},
			{PlanTaskID: "two", Worker: "codex", State: marshal.HandedIn, LimitAsk: ask(waits+"-review", "review", marshal.LimitWait)},
			{PlanTaskID: "three", Worker: "codex", State: marshal.Queued, LimitAsk: ask(moves, "build", marshal.LimitMove)},
		}}
	if _, err := rt.Store().SetMarshalRun(t.Context(), rt.ProjectID(), id, run, 0); err != nil {
		t.Fatal(err)
	}
	saved := func() marshal.Run {
		t.Helper()
		record, err := rt.Store().GetMarshalRun(t.Context(), rt.ProjectID(), id)
		if err != nil {
			t.Fatal(err)
		}
		return record.Value
	}
	before := newMarshalPanel(id, "codex", run, "")
	// As after a restart: the Board shows the run, the session has none yet.
	w.mu.Lock()
	w.state.Marshal = before
	w.mu.Unlock()

	answer, err := w.ExecuteCommand(t.Context(), "/stop")
	if err != nil || !strings.Contains(answer, "build of one, the review of two, the final check asks you again") {
		t.Fatalf("Stop = %q, %v", answer, err)
	}
	after := saved()
	for _, got := range []*marshal.LimitAsk{after.Tasks[0].LimitAsk, after.Tasks[1].LimitAsk, after.LimitAsk} {
		if got == nil || got.Answer != "" || strings.HasPrefix(got.ID, waits) || !got.ResetAt.Equal(reset) {
			t.Errorf("after Stop the question is %+v", got)
		}
	}
	if got := after.Tasks[2].LimitAsk; got == nil || got.ID != moves || got.Answer != marshal.LimitMove {
		t.Errorf("Stop changed another answer: %+v", got)
	}
	now := newMarshalPanel(id, "codex", after, "")
	if cards := workerLimitDecisions(now, time.Now()); len(cards) != 3 {
		t.Errorf("%d cards ask again, want 3", len(cards))
	}

	// The Board can still show the run as it was, and the next Marshal has only
	// what was saved.
	w.startLimitWaits(before, time.Now())
	w.startLimitWaits(now, time.Now())
	w.commandWG.Wait()
	time.Sleep(300 * time.Millisecond)
	if shown := lastShown(w); strings.Contains(shown, "starts again") {
		t.Errorf("a step started after Stop:\n%s", shown)
	}
	if again, err := w.ExecuteCommand(t.Context(), "/stop"); err != nil || strings.Contains(again, "asks you again") {
		t.Errorf("a second Stop = %q, %v", again, err)
	}
}

// A Stop that comes when the wait has just ended still wins: the step sees it
// and its card comes back.
func TestStopWinsOverAWaitThatJustEnded(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-limit-race", false)
	enableManualPlanningForTest(t, w)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Verifying, Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "one", State: marshal.Merged}},
		LimitAsk: &marshal.LimitAsk{ID: "limit-ask-1", Stage: "check", From: "codex", ResetAt: time.Now().Add(-time.Hour), Answer: marshal.LimitWait}}
	const id = "RUN-race"
	if _, err := rt.Store().SetMarshalRun(t.Context(), rt.ProjectID(), id, run, 0); err != nil {
		t.Fatal(err)
	}
	q := limitQuestion{run: id, ask: *run.LimitAsk}
	service, _, stopped, err := w.endLimitWait(t.Context(), q)
	if err != nil || stopped() {
		t.Fatalf("the wait ended with %v, stopped %v", err, stopped())
	}
	if _, err := w.ExecuteCommand(t.Context(), "/stop"); err != nil {
		t.Fatal(err)
	}
	if !stopped() {
		t.Fatal("the step does not see the Stop")
	}
	w.askLimitAgain(service, q, "")
	chatWaitFor(t, "the card to come back", func() bool {
		record, err := rt.Store().GetMarshalRun(t.Context(), rt.ProjectID(), id)
		return err == nil && record.Value.LimitAsk != nil && record.Value.LimitAsk.Answer == "" && record.Value.LimitAsk.ID != q.ask.ID
	})
}
