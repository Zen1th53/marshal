package memory

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestHistoryAndBringingBack(t *testing.T) {
	h := connected()
	m := kept(t, h, "Port", "It is 8080.")
	if err := h.EditSeen(m.ID, Text{"Port", "It is 9090.", Fact}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	steps := must[[]Step](t)(h.History(m.ID))
	if len(steps) != 3 || steps[0].What != "proposed" || steps[1].What != "kept" || steps[2].What != "changed" || steps[2].Before == nil || steps[2].Before.Body != "It is 8080." {
		t.Fatalf("%+v", steps)
	}
	if err := h.BringBack(m.ID, steps[2].At); err != nil {
		t.Fatal(err)
	}
	if now := one(t, h); now.Body != "It is 8080." {
		t.Fatal(now)
	}
	for i := range 50 {
		if err := h.EditSeen(m.ID, Text{"Port", fmt.Sprint("It is ", i), Fact}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if steps = must[[]Step](t)(h.History(m.ID)); len(steps) > 25 || steps[0].What != "proposed" || steps[len(steps)-1].Before.Body != "It is 48" {
		t.Fatal("the history grows without end, or lost its ends", len(steps))
	}

	if err := h.Forget(m.ID, "We use a socket now.", time.Time{}); err != nil {
		t.Fatal(err)
	}
	gone := must[[]Gone](t)(h.Gone())
	if len(gone) != 1 || gone[0].Title != "" || !gone[0].Kept || gone[0].Why != "We use a socket now." {
		t.Fatalf("%+v", gone)
	}
	for _, kind := range []string{"memory", "memory-gone"} { // forgotten is forgotten
		for _, r := range must[[]Record](t)(h.needs.Store.List(kind)) {
			if bytes.Contains(r.Bytes, []byte("It is")) || bytes.Contains(r.Bytes, []byte("Port")) {
				t.Fatal("the text is still kept:", string(r.Bytes))
			}
		}
	}
}

func TestWhatWasChangedElsewhereIsNotOverwritten(t *testing.T) {
	h := connected()
	seen := kept(t, h, "Port", "It is 8080.")
	if err := h.EditSeen(seen.ID, Text{"Port", "It is 1.", Fact}, seen.Changed); err != nil {
		t.Fatal(err)
	}
	if h.EditSeen(seen.ID, Text{"Port", "It is 2.", Fact}, seen.Changed) == nil || h.Forget(seen.ID, "", seen.Changed) == nil {
		t.Fatal("the other window's change is lost")
	}
	if now := one(t, h); now.Body != "It is 1." {
		t.Fatal(now)
	}

	c := must[Memory](t)(h.Propose(Text{"Deploys", "On Mondays.", Fact}, Agent, "c1"))
	if err := h.EditSeen(c.ID, Text{"Deploys", "On Fridays.", Fact}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if h.ChooseSeen(c.ID, "keep", c.Changed) == nil || h.ChooseSeen(c.ID, "drop", c.Changed) == nil {
		t.Fatal("answered for a text that the user did not see")
	}
	if err := h.ChooseSeen(c.ID, "keep", must[[]Candidate](t)(h.Waiting())[0].Changed); err != nil {
		t.Fatal(err)
	}
}

func TestAProposalTakesThePlaceOfAnOlderMemory(t *testing.T) {
	h := connected()
	old := kept(t, h, "Port of the server", "It is 8080.")
	remember := func(replaces, body string) string {
		t.Helper()
		return asked(t, h, "tools/call", fmt.Sprintf(`{"name":"memory_remember","arguments":{"title":"Port","body":%q,"kind":"fact","replaces":%q}}`, body, replaces))
	}
	if said := remember("port of  the server", "It is 9090."); !strings.Contains(said, "takes the place") {
		t.Fatal(said)
	}
	waiting := must[[]Candidate](t)(h.Waiting())
	if len(waiting) != 1 || waiting[0].Replaces == nil || waiting[0].Replaces.Body != "It is 8080." ||
		waiting[0].Choices[0] != (Choice{"keep", "Keep instead of “Port of the server”"}) {
		t.Fatalf("%+v", waiting)
	}
	if now := one(t, h); now.Body != "It is 8080." {
		t.Fatal("replaced before the user's word")
	}
	if err := h.ChooseSeen(waiting[0].ID, "keep", time.Time{}); err != nil {
		t.Fatal(err)
	}
	now := one(t, h)
	steps := must[[]Step](t)(h.History(now.ID))
	if now.ID != old.ID || now.Body != "It is 9090." || now.By != Agent || steps[len(steps)-1].What != "replaced" || len(must[[]Candidate](t)(h.Waiting())) != 0 {
		t.Fatalf("%+v %+v", now, steps)
	}

	if said := remember("No such note", "It is 1."); !strings.Contains(said, "Proposed") || !strings.Contains(said, "no kept note") {
		t.Fatal(said)
	}
	// The older one is forgotten before the answer: the proposal stands by itself.
	h.ChooseSeen(must[[]Candidate](t)(h.Waiting())[0].ID, drop, time.Time{})
	remember("Port", "It is 2.")
	if err := h.Forget(old.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	waiting = must[[]Candidate](t)(h.Waiting())
	if waiting[0].Replaces != nil || h.ChooseSeen(waiting[0].ID, "keep", time.Time{}) != nil || one(t, h).Body != "It is 2." {
		t.Fatal("not kept by itself")
	}
}

func TestEditImmediatelyAfterKeep(t *testing.T) {
	h := connected()
	p := must[Memory](t)(h.Propose(Text{"Guard", "Extension 6641", Fact}, User, ""))
	if err := h.KeepSeen(p.ID, p.Changed, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	next := Text{"Guard", "Extension 5528", Fact}
	if err := h.EditSeen(p.ID, next, p.Changed); err == nil {
		t.Fatal("the proposal revision survived Keep")
	}
	shown := one(t, h)
	if err := h.EditSeen(shown.ID, next, shown.Changed); err != nil {
		t.Fatal(err)
	}
	if got := one(t, h); got.Text != next || !got.Changed.After(shown.Changed) {
		t.Fatal(got)
	}
}
