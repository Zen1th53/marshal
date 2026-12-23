//go:build linux

package tui

import (
	"runtime"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The owner answers one card in a terminal and on the Web at the same moment,
// each another way. The first answer counts, the late one is refused, and there
// is one decision on record.
func TestTerminalAndWebAnswerOneCardAtOnce(t *testing.T) {
	pair := attachedWindows(t)
	host := pair.board.workspace
	window, client := pair.open(true)
	wins := map[string]int{}
	for round := range 9 {
		req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "this session only, read-only", Who: "Marshal"}
		host.permissions.mu.Lock()
		host.permissions.inbox = []permission.Request{req}
		host.permissions.mu.Unlock()
		var card v2Decision
		chatWaitFor(t, "the card in the terminal", func() bool {
			window.readHostView(t.Context(), client)
			for _, item := range window.boardInbox() {
				if item.Request.Object == req.Object {
					card = inboxDecision(item)
					return true
				}
			}
			return false
		})
		page := webCard(t, host)
		if page.Decision == nil || page.Decision.Kind != decisionInbox {
			t.Fatalf("the Web shows no such card: %+v", page.Decision)
		}

		var terminal error
		web := webboard.Result{Status: "not asked"}
		start := make(chan struct{})
		sent, answered := client.calls.Load(), make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, terminal = window.decideFromYou(t.Context(), card, true, "")
			close(answered)
		}()
		go func() {
			defer wg.Done()
			<-start
			switch round % 3 {
			case 0: // the terminal alone: its answer works
				return
			case 1: // the terminal's answer has a long way to the host, so it goes first
				for client.calls.Load() == sent {
					select {
					case <-answered:
						return
					default:
						runtime.Gosched()
					}
				}
			}
			web = host.webBoardAct(t.Context(), webboard.Action{Kind: "decide", Card: webboard.CardID(page), Choice: fromYouChoice, Value: "deny", Revision: page.Decision.Revision})
		}()
		close(start)
		wg.Wait()
		if (terminal == nil) == (web.Status == "done") {
			t.Fatalf("both ended the same way: terminal %v, Web %+v", terminal, web)
		}
		if round%3 == 0 && terminal != nil {
			t.Fatalf("the terminal alone: %v", terminal)
		}
		if terminal == nil {
			wins["terminal"]++
		} else {
			wins["Web"]++
		}
		events, err := host.store.ListEvents(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var decided []any
		for _, e := range events {
			if e.Type == "PERMISSION_DECIDED" && e.Data["object"] == req.Object {
				decided = append(decided, e.Data["allow"])
			}
		}
		if len(decided) != 1 || decided[0] != (terminal == nil) {
			t.Fatalf("on record %v; terminal %v, Web %+v", decided, terminal, web)
		}
		if left := host.boardInbox(); len(left) != 0 {
			t.Fatalf("the card stays: %+v", left)
		}
		if web.Status != "not asked" {
			t.Logf("terminal %v, Web %s %q", terminal, web.Status, web.Text)
		}
	}
	t.Logf("first answers: %v", wins)
}
