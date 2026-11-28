//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/permission"
)

func TestHostPermissionProposalDispatchWithoutTerminal(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	host, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	raw := json.RawMessage(`{"submission_id":"read","proposal":{"action":"read","path":"/reviewed"}}`)
	service := r.MCPService(nil)
	for range 2 {
		if _, err := host.SubmitProposal(t.Context(), launch, raw, nil); err != nil {
			t.Fatal(err)
		}
	}
	pending := host.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("pending: %+v", pending)
	}
	req := pending[0]
	expected := permission.Request{ProposalID: req.ProposalID, Kind: "read", Object: "/reviewed", Scope: "this session only, read-only", Who: "Marshal", Reason: "/permission read allow /reviewed", SourceLaunch: launch.ID, SourceOccurrence: req.ProposalID}
	if req != expected {
		t.Fatalf("changed request: %+v", req)
	}
	journal, err := r.store.PendingMarshalProposals(t.Context(), r.ProjectID())
	if err != nil || len(journal) != 1 {
		t.Fatalf("journal: %+v %v", journal, err)
	}
	var bound permission.Request
	if err := json.Unmarshal([]byte(journal[0].RequestJSON), &bound); err != nil || bound != req {
		t.Fatalf("lost durable binding: %+v %v", bound, err)
	}
	// Settled occurrences cannot regain permission authority on submission replay.
	if err := service.RecordProposalState(t.Context(), req.ProposalID, "denied", "owner denied"); err != nil {
		t.Fatal(err)
	}
	host.ResolvePermission(req.Key())
	if _, err := host.SubmitProposal(t.Context(), launch, raw, nil); err != nil {
		t.Fatal(err)
	}
	if len(host.PendingPermissions()) != 0 {
		t.Fatal("settled proposal requeued")
	}
	apply, handled, err := host.preparePermissionProposal(t.Context(), json.RawMessage(`{"action":"setting","key":"control","value":"strict"}`))
	if err != nil || !handled {
		t.Fatalf("prepare setting: %v %v", handled, err)
	}
	if err := host.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := apply("after-shutdown"); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("shutdown admitted proposal: %v", err)
	}
	if _, err := host.SubmitProposal(t.Context(), launch, raw, nil); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("shutdown admitted submission replay: %v", err)
	}
}

func TestHostPermissionProposalValidationBeforeAdmission(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	host, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	for _, payload := range []string{
		`{"action":"read","path":"relative"}`,
		`{"action":"read","path":"/line\nbreak"}`,
		`{"action":"read","path":"/` + strings.Repeat("x", 4096) + `"}`,
		`{"action":"read","path":"/one/../two"}`,
		`{"action":"continue","path":"/reviewed","provider":"unknown"}`,
		`{"action":"setting","key":"control","value":"unknown"}`,
		`{"action":"setting","key":"ultra-concurrency","value":"0"}`,
		`{"action":"setting","key":"task-tokens","value":"01"}`,
		`{"action":"setting","key":"task-tokens","value":"-1"}`,
		`{"action":"harness-verify","provider":"bad/provider"}`,
		`{"action":"memory","id":"foreign/source"}`,
		`{"action":"read","path":"/reviewed","extra":"field"}`,
		`{"action":"read","path":"/reviewed","path":"/changed"}`,
	} {
		t.Run(payload, func(t *testing.T) {
			_, handled, err := host.preparePermissionProposal(t.Context(), json.RawMessage(payload))
			if !handled || err == nil {
				t.Fatalf("invalid proposal accepted: handled=%v err=%v", handled, err)
			}
		})
	}
	if len(host.PendingPermissions()) != 0 {
		t.Fatal("invalid proposal queued authority")
	}
	if apply, handled, err := host.preparePermissionProposal(t.Context(), json.RawMessage(`{"action":"ask","question":"Which?","choices":"[]"}`)); handled || apply != nil || err != nil {
		t.Fatalf("interactive fallback: handled=%v err=%v", handled, err)
	}
}
