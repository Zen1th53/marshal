//go:build linux && !governed

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
)

// Reads of any folder apply automatically through the real queue: no popup,
// no Marshal turn, and PERMISSION_DECIDED evidence naming the runtime. A
// cross-actor request with no live Marshal waits for it instead of a popup,
// and is delivered to the Marshal once its chat is back.
func TestExtremeReadsApplyAutomatically(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-extreme-reads", false)
	w.startPermissionQueue()
	first, second := t.TempDir(), t.TempDir()
	w.queuePermission(permission.Request{Kind: "read", Object: first, Scope: "this session only, read-only", Who: "Marshal", Reason: "Continue earlier work"})
	w.queuePermission(permission.Request{ProposalID: "local-read", Kind: "read", Object: second, Scope: "this session only, read-only", Who: "Local request (unverified)", Reason: "/permission read allow " + second})
	waiting := permission.Request{ProposalID: "worker-setting", Kind: "marshal-command", Object: "/marshal settings control strict", Scope: "this project, next Marshal run", Who: "worker-1", Reason: "Apply the exact proposed setting"}
	w.queuePermission(waiting)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !(explicitReadGrant(rt, first) && explicitReadGrant(rt, second)) {
		time.Sleep(20 * time.Millisecond)
	}
	if !explicitReadGrant(rt, first) || !explicitReadGrant(rt, second) {
		t.Fatal("reads were not applied automatically")
	}
	events, err := rt.Store().ListEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	decided := map[string]bool{}
	for _, e := range events {
		if e.Type == "PERMISSION_DECIDED" && e.Data["kind"] == "read" && e.Data["allow"] == true {
			if e.Data["source"] != "marshal" || e.Data["decided_by"] != "marshal-runtime" || e.Data["decision_reason"] != extremeReadReason {
				t.Fatalf("incomplete automatic read evidence: %+v", e.Data)
			}
			decided[e.Data["object"].(string)] = true
		}
	}
	if !decided[first] || !decided[second] {
		t.Fatalf("read decisions not recorded: %v", decided)
	}
	// The worker proposal waits for the Marshal: nothing applied, no popup.
	time.Sleep(500 * time.Millisecond)
	w.permissions.mu.Lock()
	awaiting := w.permissions.build.awaiting[waiting.Key()]
	w.permissions.mu.Unlock()
	if !awaiting {
		t.Fatal("cross-actor request did not wait for the Marshal")
	}
	if n := len(w.boardInbox()); n != 0 {
		t.Fatalf("%d cards ask the owner instead", n)
	}
	if settings, _ := rt.Store().GetMarshalSettings(t.Context(), rt.ProjectID()); settings.Revision != 0 {
		t.Fatal("worker proposal applied without a Marshal decision")
	}
	// Once the Marshal chat is live the waiting request is delivered to it.
	w.attachNativeChat(newFakeChatTransport(), rt.ProjectRoot(), nil, nil, nil, nil, "", false, "claude")
	t.Cleanup(w.stopNativeChat)
	delivered := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !delivered; time.Sleep(20 * time.Millisecond) {
		w.permissions.mu.Lock()
		for _, p := range w.permissions.build.pending {
			if p.request.Key() == waiting.Key() {
				delivered = true
			}
		}
		w.permissions.mu.Unlock()
	}
	if !delivered {
		t.Fatal("waiting request was not delivered to the returning Marshal")
	}
}

func containsLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l == line {
			return true
		}
	}
	return false
}
