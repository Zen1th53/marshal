//go:build linux

package tui

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// twoSurfaces is one host with two workspaces on it: the first runs the
// Marshal chat, the second only shows the project.
func twoSurfaces(t *testing.T) (chatSide, other *Workspace, host *app.ExecutionHost, tr *quietChat) {
	t.Helper()
	chatSide, runtime := realControlWorkspace(t, "SESSION-shared-permission")
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	other = NewWorkspace(runtime.Store(), chatSide.projectID, "SESSION-second-surface")
	other.workDir = runtime.ProjectRoot()
	other.AttachRuntime(runtime, projectid.ID(runtime.ProjectIdentity()))
	t.Cleanup(func() { other.Close() })
	chatSide.executionHost, other.executionHost = host, host
	t.Cleanup(func() {
		// Work of either workspace may still look at the host.
		for _, w := range []*Workspace{chatSide, other} {
			w.workers.stop()
			w.workers.wg.Wait()
		}
		chatSide.executionHost, other.executionHost = nil, nil
	})
	tr = openQuietChat(chatSide, "claude")
	t.Cleanup(func() {
		chatSide.chat.mu.Lock()
		chatSide.chat.tr = nil
		chatSide.chat.mu.Unlock()
	})
	return chatSide, other, host, tr
}

func sharedAsk(t *testing.T, chatSide, other *Workspace, id, summary string) {
	t.Helper()
	chatSide.routeChatAsk(chattransport.PermissionAsk{ID: id, Provider: "claude", ToolName: "Bash", Summary: summary})
	chatSide.refreshInboxApprovals(t.Context())
	other.refreshInboxApprovals(t.Context())
	if a, b := len(chatSide.boardInbox()), len(other.boardInbox()); a != 1 || b != 1 {
		t.Fatalf("cards: %d where the chat runs, %d on the other surface", a, b)
	}
}

// inboxAnswer is the owner's confirmed answer on w's one card.
func inboxAnswer(t *testing.T, w *Workspace, action rune) inbox.Decision {
	t.Helper()
	w.inboxView.Update(w.boardInbox())
	item, ok := w.inboxView.Current()
	if !ok || !w.inboxView.Begin(action) {
		t.Fatalf("the card does not take %c", action)
	}
	w.inboxView.Input(item.Canonical)
	d, ok := w.inboxView.Confirm()
	if !ok {
		t.Fatal("the answer was not confirmed")
	}
	return d
}

func chatPermissionRecords(t *testing.T, w *Workspace) (n int) {
	t.Helper()
	events, err := w.runtime.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == "PERMISSION_DECIDED" && e.Data["kind"] == app.MarshalToolPermissionKind {
			n++
		}
	}
	return n
}

// A permission the Marshal chat asks for is on every surface of the host. An
// answer given on the surface that does not run the chat reaches the provider
// once, is recorded once, and takes the card off both.
func TestChatPermissionAnsweredOnAnotherSurface(t *testing.T) {
	chatSide, other, host, tr := twoSurfaces(t)
	sharedAsk(t, chatSide, other, "ask-1", "git status --short")
	late := inboxAnswer(t, chatSide, 'a')
	if err := other.decideInbox(t.Context(), inboxAnswer(t, other, 'a')); err != nil {
		t.Fatal(err)
	}
	if d, ok := tr.answers["ask-1"]; !ok || !d.Allow || tr.count != 1 {
		t.Fatalf("the provider got %+v (%d answers)", tr.answers, tr.count)
	}
	if a, b := len(chatSide.boardInbox()), len(other.boardInbox()); a != 0 || b != 0 || len(host.PendingPermissions()) != 0 {
		t.Fatalf("the answered card stays: %d and %d", a, b)
	}
	if err := chatSide.decideInbox(t.Context(), late); err == nil {
		t.Fatal("a second answer was taken")
	}
	chatSide.refreshInboxApprovals(t.Context())
	if tr.count != 1 || chatPermissionRecords(t, chatSide) != 1 || len(host.PendingPermissions()) != 0 {
		t.Fatalf("answers %d, records %d", tr.count, chatPermissionRecords(t, chatSide))
	}
}

// Two answers at the same moment: exactly one counts.
func TestChatPermissionFirstAnswerCounts(t *testing.T) {
	chatSide, other, _, tr := twoSurfaces(t)
	sharedAsk(t, chatSide, other, "ask-2", "git status --short")
	allow, deny := inboxAnswer(t, chatSide, 'a'), inboxAnswer(t, other, 'd')
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() { errs[0] = chatSide.decideInbox(context.Background(), allow) })
	wg.Go(func() { errs[1] = other.decideInbox(context.Background(), deny) })
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("both or neither answer counted: %v / %v", errs[0], errs[1])
	}
	if tr.count != 1 || tr.answers["ask-2"].Allow != (errs[0] == nil) || chatPermissionRecords(t, chatSide) != 1 {
		t.Fatalf("answers %+v (%d), records %d", tr.answers, tr.count, chatPermissionRecords(t, chatSide))
	}
}

// Closing the chat takes its cards off every surface; an answer to one that
// is still on a screen says that nobody waits for it, and records nothing.
func TestClosedChatWithdrawsItsSharedPermissions(t *testing.T) {
	chatSide, other, host, tr := twoSurfaces(t)
	sharedAsk(t, chatSide, other, "ask-3", "git status --short")
	late := inboxAnswer(t, other, 'a')
	chatSide.stopNativeChat()
	if err := other.decideInbox(t.Context(), late); err == nil || !strings.Contains(err.Error(), "no longer waits") {
		t.Fatalf("answer after the chat closed: %v", err)
	}
	other.refreshInboxApprovals(t.Context())
	if len(other.boardInbox()) != 0 || len(host.PendingPermissions()) != 0 || tr.count != 0 || chatPermissionRecords(t, other) != 0 {
		t.Fatalf("a closed chat's card stays: %d", len(other.boardInbox()))
	}
}

// A command nobody may allow is refused where the chat runs and is never a
// card anywhere.
func TestRootCommandIsNeverShared(t *testing.T) {
	chatSide, other, host, tr := twoSurfaces(t)
	chatSide.routeChatAsk(chattransport.PermissionAsk{ID: "ask-4", Provider: "claude", ToolName: "Bash", Input: []byte(`{"command":"sudo ls"}`), Summary: "sudo ls"})
	chatSide.refreshInboxApprovals(t.Context())
	other.refreshInboxApprovals(t.Context())
	if len(other.boardInbox()) != 0 || len(host.PendingPermissions()) != 0 {
		t.Fatal("a refused command is offered for an answer")
	}
	chatWaitFor(t, "the refusal", func() bool {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		d, ok := tr.answers["ask-4"]
		return ok && !d.Allow
	})
}
