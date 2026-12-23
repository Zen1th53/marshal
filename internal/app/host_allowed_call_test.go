package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// Every surface's yes goes the same way, and the views hear it before the
// provider can act on it.
func TestViewsHearAnAllowedCallBeforeTheProvider(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Permissions: true})
	view, _, err := h.LaunchNativeChat(t.Context(), marshalTestLaunch(t, driver.factory()))
	if err != nil {
		t.Fatal(err)
	}
	told, over := make(chan string, 2), make(chan string, 2)
	view.Observe(HostChatObserver{Allowed: func(ask chattransport.PermissionAsk) func() {
		told <- ask.ID
		return func() { over <- ask.ID }
	}})
	if err := view.Send(t.Context(), chattransport.Turn{ID: "one", Text: "work", Owner: true}); err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	chat.received("one")
	for _, allow := range []bool{false, true} {
		answer := driver.Ask("call")
		ask := <-view.Permissions()
		if err := view.Decide(h.owner, ask, chattransport.Decision{Allow: allow}); err != nil {
			t.Fatal(err)
		}
		<-answer
		if len(told) == 1 != allow {
			t.Fatalf("allow=%v: %d told", allow, len(told))
		}
	}
	if len(over) != 0 {
		t.Fatal("the call was over before the provider said so")
	}
	if err := view.Conversation().stop(); err != nil {
		t.Fatal(err)
	}
	if id := <-over; id != <-told {
		t.Fatalf("over: %s", id)
	}
}

func TestRefusedRoleReadsPlainly(t *testing.T) {
	e := &roleModelError{role: "primary reviewer", detail: `agy: Marshal model JSON: invalid character 'D' looking for beginning of value; codex: cannot start: exec: "codex": executable file not found in $PATH; claude: cannot start: provider limit; opencode has not passed its check`}
	const want = "No strong model for primary reviewer. Antigravity gave an answer that Marshal could not read; Codex is not installed; Claude is at its limit; opencode has not passed its check. Waiting for the owner."
	if got := e.plainReason(); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
