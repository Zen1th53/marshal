package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
)

func workspaceWithRun(t *testing.T, change func(*marshal.Run)) (*store.Store, *Workspace, context.Context) {
	t.Helper()
	st, w, ctx := acceptanceWorkspace(t)
	service := w.runtime.Marshal()
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	if _, err := service.Store.SetMarshalSettings(ctx, service.ProjectID, settings, 0); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: "finished", PlanVersion: 1, State: marshal.Verifying, Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "one", State: marshal.Merged}}}
	if change != nil {
		change(&run)
	}
	if _, err := st.SetMarshalRun(ctx, service.ProjectID, "RUN-finished", run, 0); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.runID, m.service = "RUN-finished", service
	return st, w, ctx
}

// Only the word alone is Continue. With more words it is the owner's sentence
// and goes where any other sentence goes.
func TestContinueWithMoreWordsIsASentence(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin") // no provider
	said := func(line string) string {
		t.Helper()
		_, w, ctx := acceptanceWorkspace(t)
		out, err := w.cmd.Handle(ctx, line)
		if err != nil {
			out += "\n" + err.Error()
		}
		return out
	}
	alone, sentence, other := said("/marshal continue"), said("/marshal continue the login page"), said("/marshal finish the login page")
	if sentence == alone {
		t.Errorf("a sentence was taken for Continue: %q", sentence)
	}
	if strings.ReplaceAll(sentence, "continue the", "finish the") != other {
		t.Errorf("the sentence got %q, another one %q", sentence, other)
	}
}

// While the final check of a finished run is still running, the run is not
// called finished.
func TestContinueDuringTheFinalCheck(t *testing.T) {
	st, w, ctx := workspaceWithRun(t, nil)
	_, cancel, err := w.marshalSession().reserve()
	if err != nil {
		t.Fatal(err)
	}
	defer w.marshalSession().finish(cancel)
	out, err := w.cmd.Handle(ctx, "/marshal continue")
	if err != nil || strings.Contains(out, "finished") || out != "There is no work stopped here to continue." {
		t.Fatalf("during the check: %q, %v", out, err)
	}
	if saved, err := st.GetMarshalRun(ctx, w.runtime.Marshal().ProjectID, "RUN-finished"); err != nil || saved.Revision != 1 {
		t.Fatalf("the run changed: %+v, %v", saved, err)
	}
}

// A finished run whose panel says that it stopped is taken up again, not
// answered as finished.
func TestContinueAFinishedRunThatStopped(t *testing.T) {
	_, w, ctx := workspaceWithRun(t, nil)
	saved, err := w.store.GetMarshalRun(ctx, w.runtime.Marshal().ProjectID, "RUN-finished")
	if err != nil {
		t.Fatal(err)
	}
	p := newMarshalPanel("RUN-finished", "codex", saved.Value, "")
	p.Stopped = true
	w.marshalPublish(w.marshalSession(), "RUN-finished", p)
	out, err := w.cmd.Handle(ctx, "/marshal continue")
	if err != nil || strings.Contains(out, "Nothing to continue") || !strings.Contains(out, "RUN-finished") {
		t.Fatalf("a stopped run: %q, %v", out, err)
	}
}
