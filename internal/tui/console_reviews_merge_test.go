//go:build linux

package tui

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The last task was merged and the run closed. A Marshal chat opened after
// that works under a new run ID that has no record until a plan is saved. The
// Board still shows the merged tasks, so their verdict, findings and checks
// must stay readable under the run on screen.
func TestMergedTaskKeepsItsReview(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "merged-review")
	ctx := t.Context()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.refreshBoardSettings(ctx)
	const runID, commit = "RUN-1796971328144063000", "df9f7f1f7982583e5017bff7037e2da443d1d83c"
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, runID, marshal.Run{State: marshal.Closed, Settings: settings, Tasks: []marshal.Task{
		{PlanTaskID: "order-1", Title: "Build the converter", Worker: "codex", State: marshal.Merged, ResultCommit: commit},
	}})
	if _, err := w.store.SetMarshalHandIn(ctx, runID, "order-1", 1, marshal.HandIn{
		ResultCommit: commit, FilesTouched: []string{"roman.py"}, Diff: "diff --git a/roman.py b/roman.py\n+pass\n",
		CheckResults: []marshal.CheckResult{{Command: "python3 -m unittest", Passed: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.SetMarshalReview(ctx, runID, "order-1", 1, marshal.Review{
		Reviewer: "marshal:codex", Verdict: marshal.VerdictAccept, Reasons: []string{"Every number is covered."},
	}); err != nil {
		t.Fatal(err)
	}
	// What a restarted or newly opened Board reads.
	w.marshalSession().mu.Lock()
	w.marshalSession().runID, w.marshalSession().service = "", nil
	w.marshalSession().mu.Unlock()
	w.readClosedGoal(ctx)

	page := openWebThreadPage(t, w)
	get := func(path string, out any) int {
		t.Helper()
		q, _ := http.NewRequestWithContext(ctx, http.MethodGet, page.base+path, nil)
		q.Header.Set("Authorization", "Bearer "+page.session)
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
		return r.StatusCode
	}
	check := func(when string) {
		t.Helper()
		f := webboard.FromBoard(w.webBoardFrame())
		if f.CurrentRunID != runID || len(f.Tasks) != 1 || f.Tasks[0].ID != "order-1" || f.Tasks[0].State != "merged" {
			t.Fatalf("%s: the Board does not show the merged task: run %q, tasks %+v", when, f.CurrentRunID, f.Tasks)
		}
		var d webboard.DetailsReply
		if code := get("/api/details?run="+url.QueryEscape(f.CurrentRunID), &d); code != http.StatusOK || d.Run != runID || d.Scope != runID || len(d.Tasks) != 1 {
			t.Fatalf("%s: details of the run on screen: status %d, %+v", when, code, d)
		}
		e := d.Tasks[0]
		if e.Task != "order-1" || e.Verdict != "accept" || e.Reviewer != "marshal:codex" ||
			!slices.Equal(e.Reasons, []string{"Every number is covered."}) || !slices.Contains(e.Checks, "python3 -m unittest — passed") {
			t.Fatalf("%s: the review is not complete: %+v", when, e)
		}
		var diff webboard.DiffReply
		if code := get("/api/details/page?id="+url.QueryEscape(e.DiffID), &diff); code != http.StatusOK || !strings.Contains(diff.Text, "+pass") {
			t.Fatalf("%s: the diff: status %d, %+v", when, code, diff)
		}
	}
	check("before the chat")

	opened := installWorkModeChats(t, w, rt.ProjectRoot())
	if err := w.ensureMarshalChat(ctx); err != nil || len(opened()) != 1 {
		t.Fatal("the chat did not open", err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	session := m.runID
	m.mu.Unlock()
	if session == "" || session == runID {
		t.Fatalf("fixture: the chat works under %q, not under a new run", session)
	}
	check("with a chat open")

	// Once that run is on screen as a draft, the closed run no longer
	// answers for it.
	w.setMarshalPanel(&MarshalPanel{RunID: session, State: marshal.Drafting})
	if d := w.webRunDetails(ctx); d.Run != "" || d.Scope != "" || len(d.Tasks) != 0 {
		t.Fatalf("the draft shows the details of the closed run: %+v", d)
	}
}
