//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestHostSerializesWorkspaceFallbackByLaunch(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	raw := json.RawMessage(`{"submission_id":"fallback","proposal":{"action":"architecture","reason":"Review architecture"}}`)
	entered, release := make(chan struct{}), make(chan struct{})
	var applications atomic.Int32
	results := make(chan error, 2)
	fallback := func(input MCPProposalInput) (func(string) error, error) {
		return func(id string) error {
			if applications.Add(1) == 1 {
				close(entered)
			}
			select {
			case <-release:
			case <-input.Context.Done():
				return input.Context.Err()
			}
			return r.MCPService(nil).RecordProposalState(input.Context, id, "applied", "completed")
		}, nil
	}
	submit := func(ctx context.Context, l MCPLaunch) {
		out, err := h.SubmitProposal(ctx, l, raw, fallback)
		if err == nil {
			var receipt MCPProposalReceipt
			err = json.Unmarshal(out, &receipt)
			if err == nil && receipt.State != "applied" {
				err = errors.New("submission returned before the fallback settled")
			}
		}
		results <- err
	}
	go submit(t.Context(), launch)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("fallback did not start")
	}
	go submit(t.Context(), launch)
	waitForUsers := func(want int) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			h.mu.Lock()
			waiting := h.proposalDispatches[launch.ID].users == want
			h.mu.Unlock()
			if waiting {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("submission did not enter host")
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitForUsers(2)
	// A separate launch can dispatch while the original launch is occupied.
	other := launch
	other.ID = "other-launch"
	if _, err := h.SubmitProposal(t.Context(), other, json.RawMessage(`{"submission_id":"other","proposal":{"action":"intake","language":"English"}}`), nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancelled := make(chan error, 1)
	go func() {
		_, err := h.SubmitProposal(ctx, launch, raw, fallback)
		cancelled <- err
	}()
	waitForUsers(3)
	cancel()
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled submission: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("queued submission ignored cancellation")
	}
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if got := applications.Load(); got != 1 {
		t.Fatalf("fallback applied %d times", got)
	}
	h.mu.Lock()
	remaining := len(h.proposalDispatches)
	h.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("retained %d idle launch dispatches", remaining)
	}
}

func TestHostShutdownCancelsWorkspaceFallback(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	started := make(chan struct{})
	finished := make(chan error, 1)
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	go func() {
		_, err := h.SubmitProposal(t.Context(), launch, json.RawMessage(`{"submission_id":"fallback","proposal":{"action":"requirements","card":"[]"}}`), func(input MCPProposalInput) (func(string) error, error) {
			return func(string) error {
				close(started)
				<-input.Context.Done()
				return input.Context.Err()
			}, nil
		})
		finished <- err
	}()
	select {
	case <-started:
	case err := <-finished:
		t.Fatalf("fallback failed before dispatch: %v", err)
	case <-time.After(time.Second):
		t.Fatal("fallback did not start")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := h.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("fallback survived shutdown: %v", err)
	}
}

func TestHostIntakeProposalWithoutTerminal(t *testing.T) {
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
	raw := json.RawMessage(`{"submission_id":"intake","proposal":{"action":"intake","language":"English"}}`)
	out, err := host.SubmitProposal(t.Context(), launch, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(out, &receipt); err != nil || receipt.State != "applied" {
		t.Fatalf("intake receipt: %s %v", out, err)
	}
	path := filepath.Join(statepath.Path(r.ProjectRoot()), "marshal-intake.json")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != `{"language":"English"}` {
		t.Fatalf("saved intake: %s %v", data, err)
	}
	// A settled occurrence cannot overwrite a preference subsequently updated
	// by another admitted proposal.
	if err := r.SaveMarshalIntake("French"); err != nil {
		t.Fatal(err)
	}
	if _, err := host.SubmitProposal(t.Context(), launch, raw, nil); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || string(data) != `{"language":"French"}` {
		t.Fatalf("replay rewrote intake: %s %v", data, err)
	}
	if len(host.PendingPermissions()) != 0 {
		t.Fatal("language preference conferred permission authority")
	}
}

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
		`{"action":"intake","language":" "}`,
		`{"action":"intake","language":"English\n"}`,
		`{"action":"intake","language":"` + strings.Repeat("a", 101) + `"}`,
		`{"action":"intake","language":"English","earlier_work":"untrusted"}`,
		`{"action":"read","path":"relative"}`,
		`{"action":"read","path":"/line\nbreak"}`,
		`{"action":"read","path":"/` + strings.Repeat("x", 4096) + `"}`,
		`{"action":"read","path":"/one/../two"}`,
		`{"action":"continue","path":"/reviewed","provider":"unknown"}`,
		`{"action":"setting","key":"control","value":"unknown"}`,
		`{"action":"setting","key":"work-mode","value":"auto"}`,
		`{"action":"setting","key":"work-mode","value":"manual"}`,
		`{"action":"setting","key":"work_mode","value":"auto"}`,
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
