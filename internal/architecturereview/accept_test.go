package architecturereview

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestManualAcceptWithOpenClarification(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("Manual acceptance exists only in the default edition")
	}
	r := newFixture(t, func(_ context.Context, envelope json.RawMessage) (json.RawMessage, error) {
		return resultFixture(envelope, "needs_clarification", false), nil
	})
	r.config.Manual = func() bool { return true }
	if err := applyFixture(t, r, requestFixture(t, r, "submit")); err != nil {
		t.Fatal(err)
	}
	before := waitFixture(t, r, "needs_clarification")
	if control := r.RequestControl(); before["manual"] != true || control.BlocksAccept || !control.Retry || !control.Withdraw {
		t.Fatalf("Manual request controls: %+v", control)
	}
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err != nil {
		t.Fatal(err)
	}
	after := stateFixture(t, r)
	if after["approved"] != true || !equalJSON(before["comments"], after["comments"]) {
		t.Fatalf("acceptance did not preserve the clarification: %s", mustState(r))
	}
}

func TestManualAcceptKeepsRevisionWhenChangeReplyArrivesLate(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("Manual acceptance exists only in the default edition")
	}
	answer := make(chan struct{})
	r := newFixture(t, func(ctx context.Context, envelope json.RawMessage) (json.RawMessage, error) {
		select {
		case <-answer:
			return resultFixture(envelope, "proposed_change", true), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	r.config.Manual = func() bool { return true }
	request := requestFixture(t, r, "submit")
	request["request_type"] = "change"
	request["comment"] = "Rename Capture"
	if err := applyFixture(t, r, request); err != nil {
		t.Fatal(err)
	}
	waitFixture(t, r, "running")
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err != nil {
		t.Fatal(err)
	}
	accepted := stateFixture(t, r)
	close(answer)
	after := waitFixture(t, r, "failed")
	if after["approved"] != true || after["revision"] != accepted["revision"] || after["digest"] != accepted["digest"] || !equalJSON(after["approval"], accepted["approval"]) {
		t.Fatalf("late reply changed the accepted revision: %s", mustState(r))
	}
	entry := after["comments"].([]any)[0].(map[string]any)
	if entry["error"] != "Marshal response would change an already accepted architecture revision" {
		t.Fatalf("unexpected rejection reason: %v", entry["error"])
	}
}

func TestAcceptBlockedReasonRefusesAndIsPublished(t *testing.T) {
	r := newFixture(t, nil)
	const reason = "The Marshal is still preparing the project summary."
	r.config.AcceptBlocked = func() string { return reason }
	if got := stateFixture(t, r)["accept_blocked"]; got != reason {
		t.Fatalf("published accept_blocked = %v", got)
	}
	err := applyFixture(t, r, requestFixture(t, r, "approve"))
	if err == nil || err.Error() != reason {
		t.Fatalf("blocked Accept: %v", err)
	}
	if stateFixture(t, r)["approved"] != false {
		t.Fatal("blocked Accept approved")
	}
	raw, err := os.ReadFile(filepath.Join(r.config.StateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "accept_blocked") {
		t.Fatalf("accept_blocked persisted: %s", raw)
	}
	r.config.AcceptBlocked = func() string { return "" }
	if _, present := stateFixture(t, r)["accept_blocked"]; present {
		t.Fatal("empty reason published")
	}
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err != nil {
		t.Fatal(err)
	}
}

func TestOnAcceptedRunsAfterCommit(t *testing.T) {
	r := newFixture(t, nil)
	calls := make(chan map[string]any, 2)
	r.config.OnAccepted = func(raw json.RawMessage) {
		disk, err := os.ReadFile(filepath.Join(r.config.StateDir, "state.json"))
		var saved, got map[string]any
		if err != nil || json.Unmarshal(disk, &saved) != nil || json.Unmarshal(raw, &got) != nil {
			t.Error("accepted state unreadable")
			calls <- nil
			return
		}
		got["saved"] = saved["approved"]
		calls <- got
	}
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	select {
	case got := <-calls:
		if got["approved"] != true || got["saved"] != true {
			t.Fatalf("OnAccepted state: approved=%v saved=%v", got["approved"], got["saved"])
		}
	default:
		t.Fatal("Wait returned before OnAccepted ran")
	}
	if len(calls) != 0 {
		t.Fatal("OnAccepted ran more than once")
	}
}

func TestLegacyChatAcceptanceLoadsAsDraft(t *testing.T) {
	r := newFixture(t, nil)
	state := stateFixture(t, r)
	delete(state, "layouts")
	state["approved"] = true
	state["approval"] = map[string]any{"source": "marshal_operator_command", "model_self_approval": true, "operator_instruction_ref": "operator-ref", "receipt_id": "receipt-ref", "architecture_id": state["architecture_id"], "revision": state["revision"], "digest": state["digest"], "layout_digest": state["layout_digest"], "view_version": "kiss-v1", "language": state["language"], "ui_digest": state["ui_digest"]}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(r.config.StateDir, "state.json")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	packet, err := ValidateStoredState(raw, "fixture")
	if err != nil {
		t.Fatalf("legacy chat acceptance is an error: %v", err)
	}
	var validated struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(packet, &validated); err != nil || validated.Status != "draft" {
		t.Fatalf("legacy chat acceptance status = %q (%v)", validated.Status, err)
	}
	reloaded, err := New(r.config)
	if err != nil {
		t.Fatal(err)
	}
	if got := stateFixture(t, reloaded); got["approved"] != false || got["approval"] != nil {
		t.Fatalf("legacy chat acceptance loaded as accepted: %v %v", got["approved"], got["approval"])
	}
	if err := applyFixture(t, reloaded, requestFixture(t, reloaded, "approve")); err != nil {
		t.Fatalf("owner cannot Accept again: %v", err)
	}
}

// An accepted architecture opened read-only refuses every write on every
// route and leaves the saved state and the acceptance callback untouched.
func TestAcceptedReviewRejectsAllWrites(t *testing.T) {
	r := newFixture(t, nil)
	r.config.ReadOnly = true
	accepted := 0
	r.config.OnAccepted = func(json.RawMessage) { accepted++ }
	before, err := os.ReadFile(filepath.Join(r.config.StateDir, "state.json"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	const token = "accepted-fixture-with-a-long-token"
	raw, _ := json.Marshal(requestFixture(t, r, "approve"))
	body := string(raw)
	for _, path := range []string{"/api/review", "/api/builders", "/api/design", "/api/history", "/api/conformance", "/api/codeview"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			q := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
			q.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			r.Handler(token).ServeHTTP(w, q)
			if w.Code < 400 {
				t.Fatalf("%s %s accepted: %d %s", method, path, w.Code, w.Body)
			}
		}
	}
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err == nil {
		t.Fatal("Apply accepted a read-only review")
	}
	r.Wait()
	after, _ := os.ReadFile(filepath.Join(r.config.StateDir, "state.json"))
	if string(before) != string(after) || accepted != 0 || stateFixture(t, r)["approved"] != false {
		t.Fatalf("a rejected write changed the accepted review (callbacks %d)", accepted)
	}
}

// A page whose revision was withdrawn (its run was closed without
// delivering) says so in place of the Accept, and the server refuses an
// Accept of it with the same words, live and after a reload.
func TestWithdrawnRevisionRefusesAcceptAndSaysSo(t *testing.T) {
	var proposal map[string]any
	_ = json.Unmarshal(proposalFixture(), &proposal)
	proposal["source_contract"] = map[string]any{"id": "monitor", "revision": 2, "digest": "d2"}
	raw, _ := json.Marshal(proposal)
	view, err := GenericLayouts(raw)
	if err != nil {
		t.Fatal(err)
	}
	const note = "Revision 2 was withdrawn when its run was closed. The next goal drafts a new one."
	withdrawn := false
	var asked []string
	cfg := Config{Context: t.Context(), Project: "fixture", ArchitectureID: "architecture-fixture", StateDir: filepath.Join(t.TempDir(), "state"), Proposal: raw, Layouts: view,
		Withdrawn: func(id string, revision int64, digest string) string {
			asked = append(asked, fmt.Sprintf("%s/%d/%s", id, revision, digest))
			if withdrawn {
				return note
			}
			return ""
		}}
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if s := stateFixture(t, r); s["withdrawn"] != nil || s["accept_blocked"] != nil {
		t.Fatalf("a waiting revision reads as withdrawn: %v", s["withdrawn"])
	}
	withdrawn = true
	if s := stateFixture(t, r); s["withdrawn"] != note || s["accept_blocked"] != note {
		t.Fatalf("live state: withdrawn %v blocked %v", s["withdrawn"], s["accept_blocked"])
	}
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err == nil || err.Error() != note {
		t.Fatalf("Accept of a withdrawn revision: %v", err)
	}
	if stateFixture(t, r)["approved"] != false {
		t.Fatal("a withdrawn revision was accepted")
	}
	// After a reload (a new server on the same saved state) it still says so.
	again, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if s := stateFixture(t, again); s["withdrawn"] != note {
		t.Fatalf("after reload: %v", s["withdrawn"])
	}
	if len(asked) == 0 || asked[0] != "monitor/2/d2" {
		t.Fatalf("Withdrawn was asked about %v", asked)
	}
}
