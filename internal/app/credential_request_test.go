package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/netpolicy"
	"github.com/Zen1th53/marshal/internal/permission"
)

func probeCredentialScope(r *Runtime, probe string) boundCredentialScope {
	return boundCredentialScope{Project: string(r.admittedProjectIdentity), StorageProject: r.ProjectID(), Provider: "codex", Model: "gpt-test", Purpose: "probe", Probe: probe}
}

// The request's text, the wait behind it and its end are one duration, and an
// unanswered request says that it expired, never that the provider is signed
// out.
func TestUnansweredSignInRequestExpiresAndSaysSo(t *testing.T) {
	requireOperatorCredentialDecisions(t)
	r := openNetpolRuntime(t)
	control, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	open, _, err := r.boundCredentialLease(t.Context(), probeCredentialScope(r, "PROBE-window"))
	if err != nil {
		t.Fatal(err)
	}
	if got := open.answerBy.Sub(open.created); got != credentialAnswerWindow || !open.expires.Equal(open.answerBy) {
		t.Fatalf("request is open for %s and expires %s after it was made, want %s for both", got, open.expires.Sub(open.created), credentialAnswerWindow)
	}
	if !strings.Contains(open.request.Scope, "answer by "+open.answerBy.Format("15:04:05")+" UTC") {
		t.Fatalf("request text %q does not name its own end", open.request.Scope)
	}

	queued := make(chan permission.Request, 1)
	r.SetPermissionSink(func(req permission.Request) { queued <- req })
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	scope := probeCredentialScope(r, "PROBE-unanswered")
	_, err = r.providerBroker(withBoundCredentialScope(ctx, r, scope), "codex", "gpt-test")
	req := <-queued
	if !errors.Is(err, netpolicy.ErrCredentialBroker) || !strings.Contains(err.Error(), "was not answered in time and expired") {
		t.Fatalf("unanswered request = %v", err)
	}
	if isProviderAuthFailure(err.Error()) {
		t.Fatalf("%q reads as a missing sign-in", err)
	}
	if reason := roleCheckReason(fmt.Errorf("check: %w", err), "gpt-test"); !strings.Contains(reason, "expired before it was answered") || isProviderAuthFailure("codex "+reason) {
		t.Fatalf("the planner's reason is %q", reason)
	}
	if !r.PermissionRequestEnded(req) {
		t.Fatal("expired request still counts as waiting")
	}
	if err := r.CommandPermission(control.Context(t.Context()), req, true, "late answer"); err == nil {
		t.Fatal("an expired request was allowed")
	}
	if lease := r.existingBoundCredential(scope); r.boundCredentialApproved(t.Context(), lease, "", "") {
		t.Fatal("an expired request granted the sign-in")
	}
}

func TestDeniedSignInRequestIsNotAMissingSignIn(t *testing.T) {
	requireOperatorCredentialDecisions(t)
	r := openNetpolRuntime(t)
	control, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r.SetPermissionSink(func(req permission.Request) {
		go func() { _ = r.CommandPermission(control.Context(context.Background()), req, false, "owner") }()
	})
	_, err = r.providerBroker(withBoundCredentialScope(t.Context(), r, probeCredentialScope(r, "PROBE-denied")), "codex", "gpt-test")
	if err == nil || !strings.Contains(err.Error(), "did not allow") || isProviderAuthFailure(err.Error()) {
		t.Fatalf("denied request = %v", err)
	}
	// Missing credentials still read as a missing sign-in.
	if !isProviderAuthFailure(netpolicy.ErrCredentialBroker.Error()) {
		t.Fatal("a broker without credentials no longer reads as a missing sign-in")
	}
}

// The use window starts with the answer and never outlives the step.
func TestAllowedSignInUseIsCountedFromTheAnswer(t *testing.T) {
	requireOperatorCredentialDecisions(t)
	r := openNetpolRuntime(t)
	control, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err := r.boundCredentialLease(t.Context(), probeCredentialScope(r, "PROBE-late"))
	if err != nil {
		t.Fatal(err)
	}
	// The owner answers when the request is almost over.
	r.boundCredentials.mu.Lock()
	lease.answerBy = time.Now().UTC().Add(2 * time.Second)
	lease.expires = lease.answerBy
	r.boundCredentials.mu.Unlock()
	before := time.Now()
	if err := r.CommandPermission(control.Context(t.Context()), lease.request, true, "owner"); err != nil {
		t.Fatal(err)
	}
	if use := lease.expires.Sub(before); use < 85*time.Second || use > 95*time.Second {
		t.Fatalf("allowed use lasts %s from the answer, want about 90s", use)
	}
	if !r.boundCredentialApproved(t.Context(), lease, "", "") {
		t.Fatal("the recorded allow does not match the lease")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	short, _, err := r.boundCredentialLease(ctx, probeCredentialScope(r, "PROBE-short"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CommandPermission(control.Context(ctx), short.request, true, "owner"); err != nil {
		t.Fatal(err)
	}
	if deadline, _ := ctx.Deadline(); short.expires.After(deadline) {
		t.Fatalf("allowed use ends %s after the step that asked", short.expires.Sub(deadline))
	}
}
