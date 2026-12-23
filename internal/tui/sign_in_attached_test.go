//go:build linux

package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// "Check again" in an attached window looks at once in the window and in the host,
// where the checks run.
func TestCheckAgainInAWindowReachesTheHost(t *testing.T) {
	onlyEngines(t, "claude")
	pair := attachedWindows(t)
	window, _ := pair.open(true)
	window.attached.mu.Lock()
	window.attached.view = hostView{Host: "h", Checks: map[string]app.ProviderCheck{"claude": {}}}
	window.attached.mu.Unlock()
	looks := func(w *Workspace) (uint64, bool) {
		w.v2m.mu.Lock()
		defer w.v2m.mu.Unlock()
		return w.v2m.enginesRevision, w.v2m.probe.Installed["claude"] && !w.v2m.probe.Installed["codex"]
	}
	host := pair.board.workspace
	before, _ := looks(host)
	window.lookAgainAtEngines(t.Context())
	if n, found := looks(window); n != 1 || !found {
		t.Errorf("the window looked %d times, found %v", n, found)
	}
	waitUntil(t, "the host to look again", func() bool { n, found := looks(host); return n == before+1 && found })
}

// Two windows that start at the same time ask each its own question about a
// sign-in. An answer closes the question of its own window only.
func TestEachWindowAnswersItsOwnSignInQuestion(t *testing.T) {
	for _, allow := range []bool{true, false} {
		pair := attachedWindows(t)
		var windows []*Workspace
		var clients []*ownerClient
		questions := []permission.Request{{Kind: "credential", Object: "claude", Reason: "The start of this window needs it."}, {Kind: "credential", Object: "codex", Reason: "The start of this window needs it."}}
		for i := range questions {
			w, client := pair.open(true)
			w.attached.mu.Lock()
			w.attached.view = hostView{Host: "h"}
			w.attached.mu.Unlock()
			w.permissions.mu.Lock()
			w.permissions.inbox = []permission.Request{questions[i]}
			w.permissions.mu.Unlock()
			windows, clients = append(windows, w), append(clients, client)
		}
		first, second := windows[0], windows[1]
		if !first.asksItself(questions[0].Key()) || first.asksItself(questions[1].Key()) || !second.asksItself(questions[1].Key()) || second.asksItself(questions[0].Key()) {
			t.Fatal("a window takes the other's question for its own")
		}
		calls := clients[0].calls.Load() + clients[1].calls.Load()
		if _, err := second.decideFromYou(t.Context(), inboxDecision(boardmodel.NewInboxItem(questions[0])), allow, ""); err == nil {
			t.Error("the second window answered the question of the first")
		}
		if _, err := first.decideFromYou(t.Context(), inboxDecision(boardmodel.NewInboxItem(questions[0])), allow, ""); err != nil {
			t.Fatalf("allow %v: %v", allow, err)
		}
		if a, b := len(first.boardInbox()), len(second.boardInbox()); a != 0 || b != 1 {
			t.Errorf("allow %v: %d questions wait in the window that answered, %d in the other", allow, a, b)
		}
		if got := clients[0].calls.Load() + clients[1].calls.Load() - calls; got > 1 { // the refused one may ask the host
			t.Errorf("%d answers went to the host", got)
		}
	}
}
