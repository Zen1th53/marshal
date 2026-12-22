package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/permission"
)

// An attached window shows the host's sign-in check until it has a newer one,
// and answers the question it raised itself while the host's go to the host.
func TestAttachedWindowSignInChecksAndQuestions(t *testing.T) {
	ClearAuthPreflightObservations()
	t.Cleanup(ClearAuthPreflightObservations)
	window, _ := attachedWindows(t).open(true)
	at := time.Now().Add(-time.Minute)
	hosts := permission.Request{Kind: "credential", Object: "claude"}
	own := permission.Request{Kind: "credential", Object: "codex"}
	window.attached.mu.Lock()
	window.attached.view = hostView{Host: "h", Requests: []permission.Request{hosts}, Checks: map[string]app.ProviderCheck{
		"codex": {Auth: app.ProviderAuthObservation{Provider: "codex", Status: app.AuthStatusNotSignedIn, ObservedAt: at}, SignedOutAt: at}}}
	window.attached.mu.Unlock()
	if got := window.providerCheck(nil, "codex"); !window.providerChecksOn(nil) || got.Auth.Status != app.AuthStatusNotSignedIn {
		t.Fatalf("the host's check: %+v", got)
	}
	RecordAuthPreflightObservation(AuthObservation{Provider: "codex", Status: string(app.AuthStatusSignedIn)})
	if got := window.providerCheck(nil, "codex"); got.Auth.Status != app.AuthStatusSignedIn {
		t.Fatalf("the newer check of this window: %+v", got)
	}

	window.permissions.mu.Lock()
	window.permissions.inbox = append(window.permissions.inbox, own)
	window.permissions.mu.Unlock()
	if !window.asksItself(own.Key()) || window.asksItself(hosts.Key()) {
		t.Fatal("a question went to the wrong place")
	}
}

func TestOneAccountIsNotNamed(t *testing.T) {
	limits := []vm.ProviderLimits{{Provider: "codex", Label: "~/.codex", Account: "default"},
		{Provider: "claude", Label: "~/.claude"}, {Provider: "claude", Label: "~/.claude-2"}}
	nameOnlySeveral(limits)
	if limitsAccount(limits[0]) != "" || limitsAccount(limits[1]) != "~/.claude" || limitsAccount(limits[2]) != "~/.claude-2" {
		t.Fatalf("%+v", limits)
	}
}

// A try that asked the owner is not repeated by itself; a new engine is a new
// chance.
func TestPlannerTryThatAskedIsNotRepeated(t *testing.T) {
	var s v2MarshalState
	s.probe.Installed = map[string]bool{"codex": true}
	s.plannersTried, s.triedByAsking = []string{"codex"}, true
	if s.beginPlannerChoice() {
		t.Fatal("the same question again")
	}
	s.probe.Installed["claude"] = true
	if !s.beginPlannerChoice() {
		t.Fatal("a new engine was not tried")
	}
}
