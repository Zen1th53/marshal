package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func runTestAction(t *testing.T, w *Workspace, cap webboard.SettingCapability, requestID string, payload webboard.SettingPayload) webboard.Action {
	t.Helper()
	state := w.webSettingsStateContext(t.Context())
	raw, _ := json.Marshal(payload)
	i := store.WebIntent{ProjectID: state.ProjectID, ProjectEpoch: webboard.SettingsEpoch(state.Fence), Owner: "owner", Session: "browser", RequestID: requestID, Digest: cap.Op + cap.AttemptID + string(raw), Op: cap.Op, Key: cap.Target.ID, TargetKind: cap.Target.Kind, Value: string(raw), Revision: cap.Revision, RunID: cap.RunID, AttemptID: cap.AttemptID}
	if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	return webboard.Action{Kind: "cmd", Command: &i, Commit: func(effect func() webboard.Result) webboard.Result { return effect() }}
}

func runCapability(w *Workspace, op string) (webboard.SettingCapability, bool) {
	for _, c := range w.webWorkCapabilities(w.workers.context()) {
		if c.Op == op {
			return c, true
		}
	}
	return webboard.SettingCapability{}, false
}

func mustRunCapability(t *testing.T, w *Workspace, op string) webboard.SettingCapability {
	t.Helper()
	c, ok := runCapability(w, op)
	if !ok {
		t.Fatalf("missing capability %s in %+v", op, w.webWorkCapabilities(t.Context()))
	}
	return c
}

func runReceipt(t *testing.T, w *Workspace, a webboard.Action) store.WebReceipt {
	t.Helper()
	r, err := w.store.WebReceipt(t.Context(), a.Command.ProjectID, a.Command.Owner, a.Command.RequestID, a.Command.Digest)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWebContinueRequiresSafetyDecision(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "browser-safety")
	service, _ := seedMarshalRunForReceiptTest(t, w, "work", marshal.Run{
		State: marshal.AwaitingUser,
		Pause: &marshal.Pause{
			Kind: marshal.SafetyDecisionKind, Code: marshal.CodeWallTime, NoticeID: "safety-notice",
			Action: marshal.PauseResume, ResumeState: marshal.Dispatching,
		},
	})
	action := runTestAction(t, w, mustRunCapability(t, w, "run/resume"), "10112233445566778899aabbccddeeff", webboard.SettingPayload{})
	reply := w.webWorkCommand(action)
	if reply.Status != "refused" || !strings.HasPrefix(reply.Text, "the Board changed; answer this card first: ") {
		t.Fatalf("Continue at a safety limit: %+v", reply)
	}
	run, err := service.Snapshot(t.Context(), "work")
	if err != nil || run.Pause == nil || run.Pause.NoticeID != "safety-notice" {
		t.Fatalf("Continue changed the safety decision: %+v, %v", run, err)
	}
}

func TestWebRunOpReceiptMatrix(t *testing.T) {
	for _, op := range []string{"run/stop", "run/resume"} {
		t.Run(op, func(t *testing.T) {
			w, _ := receiptTestWorkspace(t, "browser-matrix")
			cap := mustRunCapability(t, w, op)

			expired := runTestAction(t, w, cap, "50112233445566778899aabbccddeeff", webboard.SettingPayload{})
			expired.Commit = func(func() webboard.Result) webboard.Result {
				return webboard.Result{Status: "refused", Text: "authority changed"}
			}
			if r := w.webWorkCommand(expired); r.Status != "refused" {
				t.Fatalf("expired: %+v", r)
			}

			// The refused commit never entered the writer. Release its queued
			// claim as the browser does before admitting another tab.
			if _, err := w.store.RefuseWebSetting(t.Context(), *expired.Command, "authority_changed"); err != nil {
				t.Fatal(err)
			}
			stale := runTestAction(t, w, cap, "60112233445566778899aabbccddeeff", webboard.SettingPayload{})
			if out, err := w.ExecuteCommand(t.Context(), "/stop all"); err != nil || out != stopWorkAnswer {
				t.Fatalf("terminal Stop: %q %v", out, err)
			}
			if r := w.webWorkCommand(stale); r.Status != "refused" {
				t.Fatalf("stale after terminal Stop: %+v", r)
			}
			if r := runReceipt(t, w, stale); r.Status != "refused" {
				t.Fatalf("stale receipt: %+v", r)
			}

			a := runTestAction(t, w, mustRunCapability(t, w, op), "70112233445566778899aabbccddeeff", webboard.SettingPayload{})
			w.reconcileWebWork(t.Context())
			if r := runReceipt(t, w, a); r.Status != "queued" {
				t.Fatalf("before effect: %+v", r)
			}
			if r := w.webWorkCommand(a); r.Status != "done" {
				t.Fatalf("%s: %+v", op, r)
			}
			if r := w.webWorkCommand(a); r.Status != "refused" {
				t.Fatalf("replay: %+v", r)
			}
			if r := runReceipt(t, w, a); r.Status != "applied" {
				t.Fatalf("after effect: %+v", r)
			}
		})
	}
	t.Run("run/amend.deny", func(t *testing.T) {
		w, _ := receiptTestWorkspace(t, "browser-matrix-deny")
		_, _ = seedMarshalRunForReceiptTest(t, w, "work", marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "one", Worker: "codex", State: marshal.Queued}}})
		if _, ok := runCapability(w, "run/amend.deny"); ok {
			t.Fatal("deny offered without an amendment")
		}
		m := w.marshalSession()
		m.mu.Lock()
		m.amended, m.pending = true, &marshalAmendment{reason: "scope"}
		m.mu.Unlock()
		a := runTestAction(t, w, mustRunCapability(t, w, "run/amend.deny"), "80112233445566778899aabbccddeeff", webboard.SettingPayload{})
		if r := w.webWorkCommand(a); r.Status != "done" {
			t.Fatalf("deny: %+v", r)
		}
		m.mu.Lock()
		left := m.amended || m.pending != nil
		m.mu.Unlock()
		if left || runReceipt(t, w, a).Status != "applied" {
			t.Fatal("deny did not use the amendment writer")
		}
		if r := w.webWorkCommand(a); r.Status != "refused" {
			t.Fatalf("deny replay: %+v", r)
		}
	})
	t.Run("payload", func(t *testing.T) {
		for _, op := range webRunOps {
			if !webWorkOp(op) || !webRunOp(op) {
				t.Fatalf("%s is not routed to a run writer", op)
			}
		}
	})
}
