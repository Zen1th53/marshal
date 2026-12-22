//go:build linux

package tui

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// oldWorkersWorkspace is a project with two closed runs, each with the record
// of one ended worker, and the question on the Board.
func oldWorkersWorkspace(t *testing.T) (*Workspace, *app.Runtime, map[string]string) {
	t.Helper()
	w, runtime := realControlWorkspace(t, "SESSION-old-workers")
	w.crashAsk.once.Do(func() {})
	files := map[string]string{}
	for _, run := range []string{"one", "two"} {
		value := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Closed, Tasks: []marshal.Task{{PlanTaskID: "a"}}}
		if _, err := runtime.Store().SetMarshalRun(t.Context(), runtime.ProjectID(), run, value, 0); err != nil {
			t.Fatal(err)
		}
		id := "ATTEMPT-" + run
		if err := app.SaveWorkerAttempt(runtime.ProjectRoot(), app.NativeAgentRecord{AttemptID: id, RunID: run, TaskID: "a", Role: "task", Outcome: "completed", StartedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		path, err := app.WorkerAttemptPath(runtime.ProjectRoot(), id)
		if err != nil {
			t.Fatal(err)
		}
		files[run] = path
	}
	waitForCrashReport(t, "the question", func() bool { _, ok := w.oldWorkersNow(); return ok })
	return w, runtime, files
}

func oldWorkersReceipts(w *Workspace) string {
	var out []string
	for _, n := range w.noteList() {
		out = append(out, n.Text)
	}
	return strings.Join(out, "\n")
}

func shownOldWorkers(t *testing.T, w *Workspace) (v2Decision, string) {
	t.Helper()
	d, ok := w.v2HomeDecisionNow(time.Now())
	if !ok || d.kind != decisionOldWorkers {
		t.Fatalf("the card is not on the Board: %v %+v", ok, d.card)
	}
	return d, w.decisionRevision(d)
}

func recordExists(path string) bool { _, err := os.Lstat(path); return err == nil }

func TestOldWorkersCardSaysWhatAndHowMuch(t *testing.T) {
	w, _, files := oldWorkersWorkspace(t)
	d, rev := shownOldWorkers(t, w)
	if !strings.Contains(d.card.Summary, "2 workers") || !regexp.MustCompile(` take \d[\d.]* K?B\.$`).MatchString(d.card.Summary) || !strings.Contains(d.card.ChangedNote, "cannot be undone") || len(d.card.Lines) != 0 {
		t.Fatalf("card = %+v", d.card)
	}
	choices := decisionChoices(d)
	if len(choices) != 3 || choices[0] != (vm.Choice{ID: oldWorkersRemove, Key: "y", Label: "Remove them"}) ||
		choices[1] != (vm.Choice{ID: oldWorkersKeep, Key: "n", Label: "Keep"}) || choices[2] != (vm.Choice{ID: oldWorkersList, Key: "l", Label: "Show the list"}) {
		t.Fatalf("choices = %+v", choices)
	}
	home := strings.Join(renderHome(boardVisual{theme: w.theme}, vm.Board{Decision: &d.card}, homePrimary{}, 110, 24), "\n")
	for _, text := range []string{"Remove old worker records?", "y Remove them · n Keep · l Show the list", "chat"} {
		if !strings.Contains(home, text) {
			t.Errorf("Home does not say %q:\n%s", text, home)
		}
	}
	// Enter, a burst and Esc answer nothing.
	if w.handleOldWorkersKey(KeyEvent{Type: KeyEnter}, rev) {
		t.Error("Enter answered the card")
	}
	w.handleOldWorkersKey(KeyEvent{Type: KeyRune, Rune: 'y', Burst: true}, rev)
	w.handleV2DecisionKey(KeyEvent{Type: KeyEsc}, d)
	if !recordExists(files["one"]) || !recordExists(files["two"]) {
		t.Fatal("something was removed without an answer")
	}
}

// The list opens on the card, which stays answerable, and an answer to the
// card as it was before does nothing.
func TestOldWorkersListThenRemoveInTheTerminal(t *testing.T) {
	w, _, files := oldWorkersWorkspace(t)
	_, closed := shownOldWorkers(t, w)
	w.boardUI.decisionRev = closed
	w.handleOldWorkersKey(runeKey('l'), closed)
	d, open := shownOldWorkers(t, w)
	if open == closed || w.boardUI.decisionRev != open || len(d.card.Lines) != 2 || !strings.Contains(d.card.Lines[0].Text, "1 worker") || !strings.Contains(d.card.Lines[0].Text, "run ") {
		t.Fatalf("list = %q %+v", open, d.card.Lines)
	}
	w.handleOldWorkersKey(runeKey('y'), closed)
	if _, ok := w.oldWorkersNow(); !ok {
		t.Fatal("an answer to an older card was taken")
	}
	w.handleOldWorkersKey(runeKey('y'), open)
	if _, ok := w.oldWorkersNow(); ok {
		t.Error("the card stayed after the answer")
	}
	waitForCrashReport(t, "the receipt", func() bool { return strings.Contains(oldWorkersReceipts(w), "Removed the old records of 2 workers") })
	if recordExists(files["one"]) || recordExists(files["two"]) {
		t.Error("the records are still there")
	}
}

// A real key asks for Enter before anything is removed.
func TestOldWorkersRemoveKeyAsksFirst(t *testing.T) {
	w, _, files := oldWorkersWorkspace(t)
	_, rev := shownOldWorkers(t, w)
	w.handleOldWorkersKey(KeyEvent{Type: KeyRune, Rune: 'y', At: time.Now()}, rev)
	if _, ok := w.oldWorkersNow(); !ok || w.typing.ask == nil || !recordExists(files["one"]) {
		t.Fatal("one key was enough")
	}
}

func TestOldWorkersKeepInTheConsole(t *testing.T) {
	w, runtime, files := oldWorkersWorkspace(t)
	a := consoleAttention{w: w}
	if s := attentionPaint(&a, true); !strings.Contains(s, "y enter Remove them") || !strings.Contains(s, "n enter Keep") || !strings.Contains(s, "l enter Show the list") {
		t.Fatal(s)
	}
	enter := KeyEvent{Type: KeyEnter}
	attentionPress(&a, enter)
	attentionPress(&a, runeKey('l'))
	attentionPress(&a, enter)
	if s := attentionPaint(&a, true); !strings.Contains(s, "l enter Hide the list") || !strings.Contains(s, "run one") || !strings.Contains(s, "n enter Keep") {
		t.Fatal(s)
	}
	attentionPress(&a, runeKey('n'))
	attentionPress(&a, enter)
	if _, ok := w.oldWorkersNow(); ok || !strings.Contains(oldWorkersReceipts(w), "Kept the old records of 2 workers") {
		t.Fatalf("not kept: %s", oldWorkersReceipts(w))
	}
	if list, err := runtime.OldWorkerRecordsToDecide(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("asked again: %+v %v", list, err)
	}
	if !recordExists(files["one"]) || !recordExists(files["two"]) {
		t.Error("Keep removed something")
	}
}

func TestOldWorkersAnswersFromTheWeb(t *testing.T) {
	w, _, files := oldWorkersWorkspace(t)
	send := func(choice, revision string) webboard.Result {
		t.Helper()
		d, rev := shownOldWorkers(t, w)
		card := w.boardDecisionCard(d, nil)
		f := webboard.FromBoard(vm.Board{Decision: card})
		if revision == "" {
			revision = rev
		}
		return w.webDecide(f, webboard.Action{Choice: choice, Revision: revision})
	}
	_, first := shownOldWorkers(t, w)
	if res := send(oldWorkersList, ""); res.Status != "done" {
		t.Fatalf("list = %+v", res)
	}
	if res := send(oldWorkersRemove, first); res.Status != "stale" || !recordExists(files["one"]) {
		t.Fatalf("an answer to an older card = %+v", res)
	}
	if res := send(oldWorkersRemove, ""); res.Status != "started" {
		t.Fatalf("remove = %+v", res)
	}
	waitForCrashReport(t, "the receipt", func() bool { return strings.Contains(oldWorkersReceipts(w), "Removed the old records of 2 workers") })
	if recordExists(files["one"]) || recordExists(files["two"]) {
		t.Error("the records are still there")
	}
}

// What changed after the owner looked is left alone, the receipt says so, and
// the card comes back with what is there now.
func TestOldWorkersPartlyChanged(t *testing.T) {
	w, _, files := oldWorkersWorkspace(t)
	_, rev := shownOldWorkers(t, w)
	raw, err := os.ReadFile(files["one"])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files["one"], append(raw, '\n', '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.decideOldWorkers(rev, oldWorkersRemove); err != nil {
		t.Fatal(err)
	}
	waitForCrashReport(t, "the card", func() bool { _, ok := w.oldWorkersNow(); return ok })
	if !recordExists(files["one"]) || recordExists(files["two"]) {
		t.Errorf("one kept %v, two kept %v", recordExists(files["one"]), recordExists(files["two"]))
	}
	if s := oldWorkersReceipts(w); !strings.Contains(s, "Not all old worker records were removed") {
		t.Errorf("receipt = %s", s)
	}
	if d, _ := shownOldWorkers(t, w); !strings.Contains(d.card.Summary, "1 worker") {
		t.Errorf("card = %s", d.card.Summary)
	}
}

func TestOldWorkersDoNotInterruptARun(t *testing.T) {
	if oldWorkersMayAsk(&MarshalPanel{RunID: "run", run: marshal.Run{State: marshal.Dispatching}}) {
		t.Error("asks while a run is open")
	}
	if !oldWorkersMayAsk(nil) || !oldWorkersMayAsk(&MarshalPanel{RunID: "run", run: marshal.Run{State: marshal.Closed}}) {
		t.Error("never asks")
	}
}

func TestOldWorkersReceiptOfAFailure(t *testing.T) {
	disk := errors.New("remove old worker records: permission denied")
	for _, c := range []struct {
		freed int64
		err   error
		want  string
	}{
		{0, errors.Join(app.ErrWorkerRecordsChanged), "No old worker records were removed: they changed meanwhile and were left alone."},
		{2000, errors.Join(app.ErrWorkerRecordsChanged), "Not all old worker records were removed (2.0 KB freed): the rest changed meanwhile and was left alone."},
		// Some files of the entry may be gone, so it does not say none is.
		{0, errors.Join(disk), "Not all old worker records were removed (0 B freed): remove old worker records: permission denied."},
	} {
		if got := oldWorkersFailure(c.freed, c.err); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}

// The card of the run that just closed comes first; the question waits behind
// it. A key from before the card was drawn answers nothing.
func TestOldWorkersWaitBehindWhatNext(t *testing.T) {
	w, _, _ := oldWorkersWorkspace(t)
	w.openNextCard(boardmodel.RunHead{ID: "one", Done: 1, Total: 1}, false)
	if d, ok := w.v2HomeDecisionNow(time.Now()); !ok || d.kind != decisionNext {
		t.Fatalf("first card = %+v", d.card)
	}
	q := w.attentionQueue()
	if len(q.items) != 2 || q.items[1].Card.Kind != decisionOldWorkers {
		t.Fatalf("queue = %+v", q.items)
	}
	w.dismissV2Card("next:one")
	_, rev := shownOldWorkers(t, w)
	w.boardUI.decisionRev, w.boardUI.homeYesAt = rev, time.Now()
	if !w.handleHomeKey(KeyEvent{Type: KeyRune, Rune: 'n', At: time.Now().Add(-time.Second)}) {
		t.Error("the early key went elsewhere")
	}
	if _, ok := w.oldWorkersNow(); !ok || w.typing.settle != nil {
		t.Error("an early key was taken as an answer")
	}
}
