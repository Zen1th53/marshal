package terminal

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// A click at once after the start counts, although other things come in that moment. Where
// something else has come under the pointer it does not.
func TestClickRightAfterTheStart(t *testing.T) {
	_, needs := joined()
	var first sync.Once
	known := make(chan struct{})
	needs.Conversations = func(context.Context, string) ([]Conversation, error) {
		first.Do(func() { <-known })
		return []Conversation{{ID: "c", Title: "Tell me a story", At: time.Date(2026, 1, 5, 8, 0, 0, 0, time.Local)}}, nil
	}
	told := make(chan Said)
	defer close(told)
	needs.Says = func(context.Context) <-chan Said { return told }
	s := sit(t, needs)
	s.sees("[ Model and effort ]")
	close(known)
	s.sees("[ Go on with: Tell me a story ]")
	s.click("[ Model and effort ]")
	s.sees("[ Close ]")
	s.tap("[ Close ]")
	s.loses("[ Close ]")
	s.pass(time.Second)
	s.looked = false
	told <- Said{ID: "a", Text: "Something is so."}
	s.sees("Something is so.")
	s.click("[ Model and effort ]") // it has just come here
	s.taken()
	if strings.Contains(s.glass.text(), "[ Close ]") {
		t.Error("a button that had just moved was pressed")
	}
}

// The last conversation is offered also when it is known only a moment after the start.
func TestLastConversationComesLater(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	var all []Conversation
	needs.Conversations = func(context.Context, string) ([]Conversation, error) { mu.Lock(); defer mu.Unlock(); return all, nil }
	changed := make(chan struct{})
	defer close(changed)
	needs.Changed = func(context.Context) <-chan struct{} { return changed }
	s := sit(t, needs)
	s.sees("[ Model and effort ]")
	mu.Lock()
	all = []Conversation{{ID: "earlier/c", Title: "Opening hours", At: time.Date(2026, 1, 5, 8, 0, 0, 0, time.Local), ReadOnly: true}}
	mu.Unlock()
	changed <- struct{}{}
	s.sees("[ Go on with: Opening hours ]")
}

// It is also offered soon when nobody says that it is there now.
func TestLastConversationIsLookedFor(t *testing.T) {
	_, needs := joined()
	var all kept[[]Conversation]
	needs.Conversations = func(context.Context, string) ([]Conversation, error) { return all.get(), nil }
	silent := make(chan struct{})
	defer close(silent)
	needs.Changed = func(context.Context) <-chan struct{} { return silent }
	s := sit(t, needs)
	s.sees("[ Model and effort ]")
	all.set([]Conversation{{ID: "earlier/c", Title: "Opening hours", At: time.Date(2026, 1, 5, 8, 0, 0, 0, time.Local), ReadOnly: true}})
	s.sees("[ Go on with: Opening hours ]")
}

// Finished work of an earlier Marshal stands before the other notices, whatever comes first,
// and its notice goes when the work, or what went on from it, is accepted.
func TestWaitingWorkIsToldFirst(t *testing.T) {
	var mu sync.Mutex
	var runs []Run
	set := func(all ...Run) { mu.Lock(); defer mu.Unlock(); runs = all }
	changed := make(chan struct{})
	s, told := says(t, func(n *Needs) {
		n.Work.Runs = func() ([]Run, error) { mu.Lock(); defer mu.Unlock(); return runs, nil }
		n.Work.Branches = func(context.Context) ([]Branch, error) { return nil, nil }
		n.Changed = func(context.Context) <-chan struct{} { return changed }
	})
	defer close(changed)
	told <- Said{ID: "memories", Text: "1 kept."}
	told <- Said{ID: "one", Text: "Hours wait to be merged.", Opens: SaidBranch, Which: "old/hours"}
	told <- Said{ID: "two", Text: "Lamps wait to be merged.", Opens: SaidBranch, Which: "old/lamps"}
	s.sees("1 of 3")
	s.sees("Hours wait")
	brought := Run{ID: "r1", State: RunFinished, Branch: "old/hours"}
	set(brought)
	changed <- struct{}{}
	s.taken()
	s.sees("Hours wait")
	brought.GoneOn = true
	set(brought, Run{ID: "r2", From: "r1", State: RunAccepted, Branch: "marshal/hours"})
	changed <- struct{}{}
	s.sees("Lamps wait")
	s.sees("1 of 2")
	s.tap("[ All right ]")
	s.sees("1 kept.")
	s.loses("1 of 2")
}
