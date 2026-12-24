package memory

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// An engine cannot see which buttons a window has, so nothing that it reads may
// lead it to describe one.
func TestEnginesAreNotToldOfButtons(t *testing.T) {
	h := connected()
	kept(t, h, "Port", "It is 8080.")
	answer := func(method, params string) string {
		return string(h.AnswerTools(context.Background(), "c1", fmt.Appendf(nil, `{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)))
	}
	propose := func(title, replaces string) string {
		return answer("tools/call", fmt.Sprintf(`{"name":"memory_remember","arguments":{"title":%q,"body":"On Mondays.","kind":"fact","replaces":%q}}`, title, replaces))
	}
	for _, said := range []string{
		answer("initialize", "{}"), answer("tools/list", "{}"), must[string](t)(h.ForNewSession(3000)),
		propose("Shipping day", ""), propose("Shipping", "Port"), propose("Ships", "No such note"),
	} {
		for _, word := range []string{"click", " card", "Keep", "Drop"} {
			if strings.Contains(said, word) {
				t.Errorf("%q in: %s", word, said)
			}
		}
	}
	if said := propose("Day", ""); !strings.Contains(said, "not remembered yet") || !strings.Contains(said, "do not name a button") {
		t.Error(said)
	}
}

// The card of another window can still stand there after the answer.
func TestALateAnswerToAProposalThatReplacedOne(t *testing.T) {
	h := connected()
	old := kept(t, h, "Port", "It is 8080.")
	c, err := h.book.Propose("Port", "It is 9090.", "fact", "agent", "c1", old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ChooseSeen(c.ID, "keep", c.Changed); err != nil {
		t.Fatal(err)
	}
	for _, choice := range []string{"drop", "keep"} {
		if err := h.ChooseSeen(c.ID, choice, c.Changed); err == nil || !strings.Contains(err.Error(), "already answered") {
			t.Errorf("%s: %v", choice, err)
		}
	}
	if now := one(t, h); now.Body != "It is 9090." {
		t.Error(now)
	}

	c2 := must[Memory](t)(h.Propose(Text{"Ships", "On Mondays.", Fact}, Agent, "c1"))
	if h.Drop(c2.ID) != nil || h.Drop(c2.ID) != nil {
		t.Error("dropping twice is an error")
	}
}

func TestAWindowHearsWhatChangedElsewhere(t *testing.T) {
	h := connected()
	// The other window and the engine's tools work on the store at the same time.
	var mu sync.Mutex
	store := h.needs.Store
	h.Connect(Needs{Store: Store{
		Put:    func(r Record) error { mu.Lock(); defer mu.Unlock(); return store.Put(r) },
		Get:    func(k, id string) (Record, bool, error) { mu.Lock(); defer mu.Unlock(); return store.Get(k, id) },
		List:   func(k string) ([]Record, error) { mu.Lock(); defer mu.Unlock(); return store.List(k) },
		Delete: func(k, id string) error { mu.Lock(); defer mu.Unlock(); return store.Delete(k, id) },
	}})
	// A damaged memory must not make it deaf.
	if err := h.needs.Store.Put(Record{Kind: "memory", Key: "bad", Bytes: []byte("{")}); err != nil {
		t.Fatal(err)
	}
	elsewhere := New()
	elsewhere.Connect(h.needs)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed := h.waitingChanged(ctx, time.Millisecond)
	hears := func(what string) {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("not heard:", what)
		}
	}
	m := must[Memory](t)(elsewhere.Propose(Text{"Ships", "On Mondays.", Fact}, Agent, "c1"))
	hears("a proposal")
	if err := elsewhere.Choose(m.ID, "keep"); err != nil {
		t.Fatal(err)
	}
	hears("the answer")
	select {
	case <-changed:
		t.Fatal("a signal without a change")
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	select {
	case _, open := <-changed:
		if open {
			t.Fatal("a signal without a change")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not closed")
	}
}
