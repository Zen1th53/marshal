package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// /diff <task> opens what that task handed in, also when another task of the
// finished run changed the same file. s goes on to the project's own sources, S
// comes back, and both go round. A task without a hand-in and a name that is
// nothing open no view and say so.
func TestDiffOfATaskAndItsSwitch(t *testing.T) {
	w := workerWorkspace(t)
	if _, err := app.Bootstrap(t.Context(), w.workDir); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.Open(t.Context(), w.workDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	w.AttachRuntime(runtime, projectid.ID(runtime.ProjectIdentity()))
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, GoalBinding: "Rate limiting", State: marshal.Closed, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{
		{PlanTaskID: "one", Title: "one", State: marshal.Merged}, {PlanTaskID: "two", Title: "two", State: marshal.Merged}, {PlanTaskID: "empty", Title: "empty", State: marshal.Merged}}}
	st := runtime.Store()
	if _, err := st.SetMarshalRun(t.Context(), runtime.ProjectID(), "RUN", run, 0); err != nil {
		t.Fatal(err)
	}
	for _, task := range run.Tasks {
		if _, err := st.SetMarshalTask(t.Context(), "RUN", task, 0); err != nil {
			t.Fatal(err)
		}
		if task.PlanTaskID == "empty" {
			continue
		}
		diff := "diff --git a/same.txt b/same.txt\n--- a/same.txt\n+++ b/same.txt\n@@ -1 +1 @@\n-old\n+line of " + task.PlanTaskID + "\n"
		if _, err := st.SetMarshalHandIn(t.Context(), "RUN", task.PlanTaskID, 1, marshal.HandIn{BaseCommit: "base", ResultCommit: "result", Diff: diff}); err != nil {
			t.Fatal(err)
		}
	}
	w.lastRun.Store(&finishedRun{panel: newMarshalPanel("RUN", "claude", run, ""), revision: 1})
	// Of the working tree only one new file is not known to git.
	gitOutputInDir(t, w.workDir, "add", "-A")
	gitOutputInDir(t, w.workDir, "-c", "user.name=synthetic", "-c", "user.email=synthetic@example.invalid", "-c", "commit.gpgSign=false", "commit", "-qm", "the project")
	if err := os.WriteFile(filepath.Join(w.workDir, "unsaved.txt"), []byte("unsaved words\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.diffViewer = NewDiffViewer(nil, w.workDir)
	shown := func() string { return StripANSI(strings.Join(w.diffViewer.Render(100, 30), "\n")) }

	for name, says := range map[string]string{"empty": "Nothing to show: task empty has no diff to show yet.", "nothing": "is no task of this run and none of the last commits"} {
		if out := typed(t, w, "/diff "+name); !strings.Contains(out, says) || w.diffViewer.IsOpen() {
			t.Fatalf("/diff %s: %q, open %v", name, out, w.diffViewer.IsOpen())
		}
	}
	for _, name := range []string{"one", "two"} {
		other := map[string]string{"one": "two", "two": "one"}[name]
		if out := typed(t, w, "/diff "+name); !strings.Contains(out, "s: next source") {
			t.Fatalf("/diff %s: %q", name, out)
		}
		if text := shown(); !strings.Contains(text, "line of "+name) || strings.Contains(text, "line of "+other) || !strings.Contains(text, "Task "+name) {
			t.Fatalf("/diff %s shows:\n%s", name, text)
		}
	}

	events := make(chan func(), 8)
	w.uiEvents = events
	press := func(key rune) string {
		t.Helper()
		if !w.switchDiffSource(t.Context(), KeyEvent{Type: KeyRune, Rune: key}) {
			t.Fatalf("%c was not taken", key)
		}
		if w.switchDiffSource(t.Context(), KeyEvent{Type: KeyRune, Rune: key}) {
			t.Fatalf("%c was taken again while the next source is read", key)
		}
		(<-events)()
		return w.diffViewer.source
	}
	if got := press('s'); got != app.DiffSourceTree || !strings.Contains(shown(), "untracked: 1 files") {
		t.Fatalf("after s: %s\n%s", got, shown())
	}
	if got := press('S'); got != diffSourceTask+"two" || !strings.Contains(shown(), "line of two") {
		t.Fatalf("after S: %s\n%s", got, shown())
	}
	last := press('S')
	if last == app.DiffSourceTree || last == diffSourceTask+"two" {
		t.Fatalf("S from the first source gives %s", last)
	}
	if got := press('s'); got != diffSourceTask+"two" {
		t.Fatalf("s from the last source gives %s", got)
	}
	// A view closed while the next source is read stays closed.
	w.switchDiffSource(t.Context(), KeyEvent{Type: KeyRune, Rune: 's'})
	w.diffViewer.Close()
	(<-events)()
	if w.diffViewer.IsOpen() {
		t.Fatal("a closed view came back")
	}
}
