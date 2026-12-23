package app

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// Only the five kinds the owner settles become a card, and only after every
// re-delivery; no number of unanswered tries leads to anything else.
func TestSettleUnansweredNeverGrants(t *testing.T) {
	r := openNetpolRuntime(t)
	for _, kind := range []string{"memory", "read", "credential"} {
		for unanswered := 1; unanswered <= 50; unanswered++ {
			want := AuthorityAskAgain
			if unanswered > 5 {
				want = AuthorityWaitsForOwner
			}
			if got := r.SettleUnanswered(permission.Request{Kind: kind, Object: "object"}, unanswered, 5); got != want {
				t.Fatalf("%s after %d unanswered tries: %v, want %v", kind, unanswered, got, want)
			}
		}
	}
	for _, kind := range []string{"marshal-command", "merge", "tool", "project-contract"} {
		if OwnerSettlesUnanswered(kind) || r.SettleUnanswered(permission.Request{Kind: kind}, 50, 5) != AuthorityAskAgain {
			t.Fatalf("%s no longer waits for the Marshal", kind)
		}
	}
	for _, req := range []permission.Request{
		{Kind: "network", RunID: "RUN-over", Object: "packages.example:443"},
		{Kind: "credential-bound", Object: "codex", ApprovalBinding: "CRED-BOUND-over"},
	} {
		if got := r.SettleUnanswered(req, 6, 5); got != AuthorityNothingToDecide {
			t.Fatalf("%s of an ended run: %v", req.Kind, got)
		}
	}
}

// A worker's one-invocation sign-in request waits while it is open: holding
// it decides nothing, and the owner's answer applies once.
func TestHeldBoundCredentialWaitsForItsAnswer(t *testing.T) {
	r := openNetpolRuntime(t)
	control, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := control.Context(t.Context())
	scope := boundCredentialScope{Project: string(r.admittedProjectIdentity), StorageProject: r.ProjectID(), Provider: "codex", Model: "gpt-test", Purpose: "probe", Probe: "PROBE-held"}
	lease, _, err := r.boundCredentialLease(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	req := lease.request
	if got := r.SettleUnanswered(req, 6, 5); got != AuthorityWaitsForOwner {
		t.Fatalf("open request: %v", got)
	}
	if err := r.HoldForOwner(ctx, req, "decision-1", "claude", "decision timeout", 6); err != nil {
		t.Fatal(err)
	}
	if held, err := r.HeldForOwner(ctx, req); err != nil || !held || lease.decided {
		t.Fatalf("held=%v decided=%v err=%v", held, lease.decided, err)
	}
	if err := r.CommandPermission(ctx, req, true, "operator inbox; test"); err != nil {
		t.Fatal(err)
	}
	if held, err := r.HeldForOwner(ctx, req); err != nil || held || !lease.allowed {
		t.Fatalf("held=%v allowed=%v err=%v", held, lease.allowed, err)
	}
	if err := r.CommandPermission(ctx, req, true, "operator inbox; test"); err == nil {
		t.Fatal("the answer applied twice")
	}
}

// A project keeps what it already had: a folder an older version allowed by
// itself stays allowed, and only requests that really wait come back.
func TestWaitingRequestsAndSavedGrantsSurviveReopen(t *testing.T) {
	r := openNetpolRuntime(t)
	control, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := control.Context(t.Context())
	saved := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "session", Who: "worker-1", Reason: "saved by an older version"}
	if err := r.CommandPermission(ctx, saved, true, "marshal"); err != nil {
		t.Fatal(err)
	}
	waiting := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "session", Who: "worker-1", Reason: "still waiting"}
	other := waiting
	other.Who = "worker-2"
	for range 2 {
		if err := r.HoldForOwner(ctx, waiting, "decision-1", "claude", "decision timeout", 6); err != nil {
			t.Fatal(err)
		}
	}
	root := r.ProjectRoot()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	grants, err := reopened.OperatorReadGrants(t.Context())
	if err != nil || len(grants) != 1 || !grants[0].Allowed || !reopened.HasReadGrant(saved.Object) {
		t.Fatalf("saved grant after reopening: %+v %v", grants, err)
	}
	for _, c := range []struct {
		req  permission.Request
		want bool
	}{{saved, false}, {waiting, true}, {other, false}} {
		if held, err := reopened.HeldForOwner(t.Context(), c.req); err != nil || held != c.want {
			t.Fatalf("%q by %s waits: %v, want %v (%v)", c.req.Reason, c.req.Who, held, c.want, err)
		}
	}
	events, err := reopened.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	waits := 0
	for _, e := range events {
		if e.Type == authorityWaitingForOwner {
			waits++
		}
	}
	if waits != 1 {
		t.Fatalf("%d waits recorded, want one", waits)
	}
}

// A secret in a request's reason is not copied into the wait record.
func TestHeldRequestDropsSecrets(t *testing.T) {
	r := openNetpolRuntime(t)
	secret := "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	req := permission.Request{Kind: "read", Object: t.TempDir(), Who: "worker-1", Reason: "use " + secret}
	if err := r.HoldForOwner(t.Context(), req, "decision-1", "claude", "decision timeout", 6); err != nil {
		t.Fatal(err)
	}
	events, err := r.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var wait model.Event
	for _, e := range events {
		if e.Type == authorityWaitingForOwner {
			wait = e
		}
	}
	if wait.Data["reason"] != "Secrets were dropped." || time.Since(wait.Timestamp) > time.Minute {
		t.Fatalf("wait record: %+v", wait)
	}
}
