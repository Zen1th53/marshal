package marshal

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// echoing answers one message of the user with these words, as an engine that repeats a fact.
type echoing struct {
	*duo
	asked, reply string
}

func (e *echoing) Send(ctx context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	if e.reply == "" || !strings.HasSuffix(m.Text, e.asked) {
		return e.duo.Send(ctx, to, m)
	}
	s := e.of(to)
	e.mu.Lock()
	e.told = append(e.told, heardBy{s, s.mode, m.Text})
	e.mu.Unlock()
	out := make(chan engines.Event, 2)
	out <- engines.Event{Kind: engines.KindText, Text: e.reply}
	out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Claude Code"}}
	close(out)
	return out
}

func (d *duo) heard(from int) []heardBy {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.told[from:])
}

// What was forgotten reaches no engine again, by no way in which earlier words get to one, and
// whatever words it was said in. What was only dropped is told on with its conversation.
func TestForgottenReachesNoEngineByAnyWay(t *testing.T) {
	const pricing = "Los precios van siempre sin ZORZAL5 decimales"
	const guard = "Which number does the guard have now?"
	for _, c := range []struct {
		name, asked, reply string // the first conversation
		second             string // what the user says in another one, from which the note then comes
		title, body        string
		byHand             bool     // the user wrote the note, so nothing says where it was said
		edits              []string // later wordings of it
		marker             string
		drop               bool
	}{
		{name: "the reply repeats an earlier wording", asked: guard, reply: "It was 4417, and now it is 5528.", title: "Guard", body: "The guard has the number 4417.", byHand: true,
			edits: []string{"The guard has the number 5528.", "The guard has the number 6641."}, marker: "4417"},
		{name: "other words in the source", asked: "Never put a ZORZAL5 fraction in a price, please", title: "Pricing", body: "Prices are whole sums only.", marker: "ZORZAL5"},
		{name: "the exact words", asked: "Prices are whole ZORZAL5 sums only.", title: "Pricing", body: "Prices are whole ZORZAL5 sums only.", marker: "ZORZAL5"},
		{name: "without a source", asked: "Never put a ZORZAL5 fraction in a price, please", title: "Pricing", body: "Prices are whole sums only.", byHand: true, marker: "ZORZAL5"},
		{name: "another language", asked: pricing, title: "Amounts", body: "Only whole sums are permitted.", byHand: true, marker: "ZORZAL5"},
		{name: "said in two conversations", asked: pricing, second: "Only whole sums are permitted.", title: "Amounts", body: "Only whole sums are permitted.", marker: "ZORZAL5"},
		{name: "dropped", asked: "The store in the north opens with ZORZAL5", title: "Store", body: "Store code ZORZAL5.", marker: "ZORZAL5", drop: true},
		{name: "dropped, the exact words", asked: "Store code ZORZAL5.", title: "Store", body: "Store code ZORZAL5.", marker: "ZORZAL5", drop: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			alone(t)
			folder, state := t.TempDir(), t.TempDir()
			d := &duo{playedEngine: &playedEngine{Head: engines.New()}}
			r := beginWith(t, &echoing{d, c.asked, c.reply}, folder, state)
			defer func() { r.close() }()
			p, f := startPage(t, r)
			fresh := func() frame {
				p.conversation(p.last, "new", "")
				return p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
			}
			// It can be the one that is open already. A frame from before it was opened again looks the
			// same then, but its buttons are spent. So this waits for the page that is opened now;
			// there is one only after the reply has really ended.
			open := func(id string, turns int) frame {
				before := p.shows("the end of the reply", rawHas(`"answering":false`)).Conversation.ID
				p.conversation(p.last, "resume", id)
				return p.until("the conversation", func(f frame) bool { return f.Conversation.ID != before && ended(turns)(f) })
			}
			say := func(f frame, text string, turns int) frame {
				t.Helper()
				p.say(f, text)
				f, _ = p.both("the reply to "+text, turns)
				r.reallyOver(t, turns)
				return f
			}

			// last is the conversation that was used last.
			last := func() string {
				all, err := r.conversation.Conversations()
				if err != nil {
					t.Fatal(err)
				}
				return slices.MaxFunc(all, func(a, b conversation.Summary) int { return a.Last.Compare(b.Last) }).ID
			}

			f = say(f, c.asked, 1)
			first := last()
			if c.second != "" {
				say(fresh(), c.second, 1)
			}
			by, source := memory.Agent, last()
			if c.byHand {
				by, source = memory.User, ""
			}
			one, err := r.memory.Propose(memory.Text{Title: c.title, Body: c.body, Kind: memory.Fact}, by, source)
			if err != nil {
				t.Fatal(err)
			}
			p.shows("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 })
			decided := func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 }
			if c.drop {
				p.do("memory", "choose", map[string]any{"id": one.ID, "choice": "drop", "seen": one.Changed})
				p.until("the decision", decided)
				if say(open(first, 1), "Go on", 2); len(d.sessions("claude")) != 1 {
					t.Fatal("the session did not go on after a drop")
				}
				say(fresh(), "Hello", 1)
				if text := d.last(t, "claude").text; !strings.Contains(text, c.marker) {
					t.Fatalf("the earlier conversation is not told any more: %q", text)
				}
				return
			}

			p.do("memory", "choose", map[string]any{"id": one.ID, "choice": "keep", "seen": one.Changed})
			p.until("the decision", decided)
			for _, body := range c.edits {
				kept, _ := r.memory.Search("")
				p.do("memory", "edit", map[string]any{"id": one.ID, "title": c.title, "body": body, "kind": "fact", "seen": kept[0].Changed})
			}
			say(fresh(), "Hello", 1)
			told := last()
			if text := d.last(t, "claude").text; !strings.Contains(text, c.marker) {
				t.Fatalf("it was not told before either, so this shows nothing: %q", text)
			}
			kept, _ := r.memory.Search("")
			before, old := len(d.heard(0)), d.sessions("claude")
			p.do("memory", "delete", map[string]any{"id": one.ID, "seen": kept[0].Changed})
			if f = p.shows("the sentence about it", rawHas("cannot take back what it already sent")); strings.Contains(f.raw, "null") && len(kept) != 1 {
				t.Fatal(kept)
			}
			from := 0
			nowhere := func(way string) {
				t.Helper()
				all := d.heard(before + from)
				if len(all) == 0 {
					t.Fatalf("%s: nothing was sent", way)
				}
				from += len(all)
				for _, h := range all {
					if i := strings.Index(h.text, c.marker); i >= 0 {
						t.Errorf("%s: %s is told …%s…", way, h.order.Engine, h.text[max(0, i-150):min(len(h.text), i+50)])
					}
					if slices.ContainsFunc(old, func(s *duoSession) bool { return s == h.duoSession || s.id == h.order.Resume }) {
						t.Errorf("%s: a session from before goes on: %+v", way, h.order)
					}
				}
			}
			// Each message begins a sentence of its own, so that the reply is a plain yes.
			say(open(told, 1), "Say more", 2)
			nowhere("the conversation that was told of it")
			f = say(open(first, 1), "Say more", 2)
			nowhere("the conversation where it was said")
			p.shows("how many messages were left out", rawHas("Marshal left out 1 earlier message to protect your privacy."))
			if f.Thread.Turns[0].Prompt != c.asked {
				t.Fatalf("the user does not see their own words any more: %+v", f.Thread.Turns[0])
			}
			f = say(p.addSecond(f), "Both of you", 3)
			nowhere("a second model that comes there")
			p.press(f, map[string]any{"action": "swap"})
			f = say(p.until("the swap", func(f frame) bool { return f.Marshal.Provider == "codex" }), "The other way", 4)
			nowhere("another engine that takes over there")
			if got := p.ask("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "copy", "target": f.Conversation.ID,
				"turn": drawn(f).Thread.Turns[1].ID, "request": "copy" + c.name}); got["status"] != "done" {
				t.Fatal(got)
			}
			say(p.until("the copy", ended(1)), "Another way", 2)
			nowhere("a copy")
			say(fresh(), "Good morning", 1)
			nowhere("a new conversation")

			r.close()
			d = &duo{playedEngine: &playedEngine{Head: engines.New()}}
			r = beginWith(t, d, folder, state)
			before, from = 0, 0
			p, _ = startPage(t, r)
			say(open(first, 4), "After the night", 5)
			nowhere("the same conversation after a restart")
			say(fresh(), "Good evening", 1)
			nowhere("a new conversation after a restart")
			if text := d.last(t, "claude").text + d.last(t, "codex").text; !strings.Contains(text, "Good morning") {
				t.Errorf("what was said since is not told: %q", text)
			}
		})
	}
}

// What the user keeps, and the state of the work, are told after something else was forgotten.
func TestForgettingLeavesTheRest(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	for title, body := range map[string]string{"Harbour": "Ships enter before noon.", "Gate": "KESTREL42 unlocks it."} {
		p.do("memory", "propose", map[string]any{"title": title, "body": body, "kind": "fact"})
		one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	gate, err := r.memory.Search("Gate")
	if err != nil || len(gate) != 1 {
		t.Fatal(gate, err)
	}
	p.do("memory", "delete", map[string]any{"id": gate[0].ID, "seen": gate[0].Changed})
	p.say(f, "Hello")
	p.until("the reply", ended(1))
	if text := d.last(t, "claude").text; !strings.Contains(text, "Harbour") {
		t.Fatalf("another memory is not told any more: %q", text)
	}
	// The part of the drawing that the user picks now goes with the message, also to a new session.
	p.conversation(p.last, "new", "")
	p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	for range r.needsOfWeb().Conversation.Send(t.Context(), web.Message{Text: "Explain it", About: "The part Quay unlocks it.", AboutName: "Quay", Engine: "claude"}) {
	}
	if text := d.last(t, "claude").text; !strings.Contains(text, "The part Quay unlocks it.") || !strings.Contains(text, "Harbour") {
		t.Fatalf("the picked part or a kept memory is not told: %q", text)
	}
	if text := r.makes(r.knownFor("Paint the harbour")); !strings.Contains(text, "Harbour") {
		t.Fatalf("a worker is not told of another memory: %q", text)
	}
}

// A kept memory that says only what was forgotten is not told to engines. Both windows name it,
// and a changed word of the user lets engines be told again.
func TestWithheldMemoryIsNamed(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	says := r.needsOfTerminal(nil).Says(t.Context())
	for title, body := range map[string]string{"Harbour": "Ships enter before noon.", "Gate": "KESTREL42 unlocks it.", "Door": "KESTREL42 unlocks it now."} {
		p.do("memory", "propose", map[string]any{"title": title, "body": strings.TrimSuffix(body, " now."), "kind": "fact"})
		one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	named := func(title string) memory.Memory {
		all, err := r.memory.Search(title)
		if err != nil || len(all) != 1 {
			t.Fatal(title, all, err)
		}
		return all[0]
	}
	gate := named("Gate")
	p.do("memory", "delete", map[string]any{"id": gate.ID, "seen": gate.Changed})
	const part = "Engines are not told these kept memories"
	p.shows("the note that is withheld", func(f frame) bool {
		text, button := f.notice(part)
		return strings.HasSuffix(text, "\nDoor") && button == "Open Memory memory/"
	})
	marked := false // what the Forget means, which stands before older cards there
	soonTrue(t, "the same in the terminal", func() bool {
		s := next(t, says)
		if strings.Contains(s.Text, "cannot take back what it already sent") {
			marked = s.Forgotten
		}
		return strings.Contains(s.Text, part) && strings.Contains(s.More, "Door")
	})
	if !marked {
		t.Error("the terminal does not know what the Forget said")
	}
	if text := r.known("", "claude"); strings.Contains(text, "KESTREL42") || !strings.Contains(text, "Harbour") {
		t.Fatalf("engines are told %q", text)
	}
	door := named("Door")
	p.do("memory", "edit", map[string]any{"id": door.ID, "title": "Door", "body": "KESTREL42 unlocks it now.", "kind": "fact", "seen": door.Changed})
	p.until("nothing is withheld", func(f frame) bool { text, _ := f.notice(part); return text == "" })
	if text := r.known("", "claude"); !strings.Contains(text, "KESTREL42") {
		t.Fatalf("engines are still not told: %q", text)
	}

	// The next one is named although the user closes the notice in between.
	for _, title := range []string{"Quay", "Pier"} {
		p.do("memory", "propose", map[string]any{"title": title, "body": "HERONLAKE lies there.", "kind": "fact"})
		one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	r.before.say(notice{id: withheldNotes, text: part})
	r.needsOfTerminal(nil).PutAway(t.Context(), withheldNotes)
	quay := named("Quay")
	p.do("memory", "delete", map[string]any{"id": quay.ID, "seen": quay.Changed})
	p.shows("the next one that is withheld", func(f frame) bool { text, _ := f.notice(part); return strings.HasSuffix(text, "\nPier") })

	// One press beside the memory tells it again.
	if text := r.known("", "claude"); strings.Contains(text, "HERONLAKE") {
		t.Fatalf("engines are told %q", text)
	}
	pier := named("Pier")
	if got := p.ask("/api/do", map[string]any{"section": "memory", "action": "tellagain", "id": pier.ID, "seen": pier.Changed}); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	p.until("nothing is withheld again", func(f frame) bool { text, _ := f.notice(part); return text == "" })
	if text := r.known("", "claude"); !strings.Contains(text, "HERONLAKE") {
		t.Fatalf("engines are still not told: %q", text)
	}

	// The terminal window marks it too, and has the same button.
	glass := r.needsOfTerminal(nil).Memory
	p.do("memory", "delete", map[string]any{"id": named("Harbour").ID, "seen": named("Harbour").Changed})
	left, err := glass.Search("Pier")
	if err != nil || len(left) != 1 || left[0].Withheld {
		t.Fatalf("%+v %v", left, err)
	}
	if err := glass.Add("Basin", "GANNET opens it.", "fact"); err != nil {
		t.Fatal(err)
	}
	if err := glass.Add("Bridge", "GANNET opens it.", "fact"); err != nil {
		t.Fatal(err)
	}
	if err := glass.Forget(named("Basin").ID, "", named("Basin").Changed); err != nil {
		t.Fatal(err)
	}
	left, err = glass.Search("Bridge")
	if err != nil || len(left) != 1 || !left[0].Withheld {
		t.Fatalf("not marked in the terminal: %+v %v", left, err)
	}
	if err := glass.TellAgain(left[0].ID, left[0].Changed); err != nil {
		t.Fatal(err)
	}
	if left, _ = glass.Search("Bridge"); left[0].Withheld || !strings.Contains(r.known("", "claude"), "GANNET") {
		t.Fatalf("still not told: %+v", left)
	}
}

// After a Forget the page marks what engines are not told any more, and only that. The words of
// work from before it stay with the user too: the tools of an engine tell only how it stands.
func TestWhatIsNotToldAnyMoreIsMarked(t *testing.T) {
	w := keptAsTree(t)
	k := w.ordersRefunds()
	w.p.until("the reply", ended(1))
	status := func() string {
		return w.askTools("marshal-work", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"work_status","arguments":{}}}`)
	}
	if said := status(); !strings.Contains(said, "Give refunds") {
		t.Fatalf("not told before: %s", said)
	}
	w.p.forgets(w.r, "Gate", "HERONLAKE opens it")
	w.p.shows("the mark", rawHas(`"withheld":true`))
	past, err := w.r.needsOfTerminal(nil).OpenConversation(t.Context(), w.talks()["Please refund"])
	if err != nil || len(slices.DeleteFunc(slices.Clone(past), func(p terminal.Past) bool { return !p.Withheld })) != 1 {
		t.Fatalf("not marked once in the terminal: %+v %v", past, err)
	}
	if said := status(); strings.Contains(said, "Give refunds") || !strings.Contains(said, k.ID) {
		t.Fatalf("told after a Forget: %s", said)
	}
	w.say("Hello")
	f := w.p.until("the next reply", ended(2))
	if n := strings.Count(f.raw, `"withheld":true`); n != 1 {
		t.Fatalf("%d turns are marked", n)
	}
	if on := w.run("the work", "Give refunds", finished); on.ID != k.ID {
		t.Fatal("the user does not see it any more")
	}
}

// A message that was put together before the click does not go out after it.
func TestNothingGoesOutWithAnOldPermission(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Hello")
	p.until("the reply", ended(1))
	old := r.replayRevision()
	one, err := r.memory.Propose(memory.Text{Title: "Gate", Body: "The gate opens at noon.", Kind: memory.Fact}, memory.User, "")
	if err != nil {
		t.Fatal(err)
	}
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": "keep", "seen": one.Changed})
	kept, _ := r.memory.Search("")
	p.do("memory", "delete", map[string]any{"id": one.ID, "seen": kept[0].Changed})
	if r.ifStill(old, func() { t.Error("it went out") }) {
		t.Fatal("the old permission still counts")
	}
	if _, may := r.sessionOfWorker(keyOfWorker("worker-1", old)); may {
		t.Fatal("a worker's session from before goes on")
	}
	if key, may := r.sessionOfWorker(keyOfWorker("worker-2", r.replayRevision())); !may || key != "worker-2" {
		t.Fatalf("a worker's session from after does not go on: %q", key)
	}
	if d.count("claude") != 1 {
		t.Fatal("something else was sent")
	}
	if at := oldestOf([]string{"20260102-030405-ab", "20250102-030405-cd"}); !at.Equal(time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)) || !oldestOf([]string{"20250102-030405-cd", "x"}).IsZero() {
		t.Fatalf("the time of a turn is %v", at)
	}
}

// A saved copy from before the click does not bring back what was forgotten, neither the memory
// nor the conversations of before. What was only kept then comes back.
func TestForgottenStaysSoAfterACopyIsBroughtBack(t *testing.T) {
	starts := living(t, t.TempDir(), t.TempDir())
	r := next(t, starts)
	p, _ := startPage(t, r)
	for title, body := range map[string]string{"Harbour": "Ships enter before noon.", "Gate": "KESTREL42 unlocks it."} {
		p.do("memory", "propose", map[string]any{"title": title, "body": body, "kind": "fact"})
		one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	p.do("copies", "save", map[string]any{}) // with the titles from before
	all, _, err := r.opened.Copies()
	if err != nil || len(all) != 1 {
		t.Fatalf("not one copy: %+v %v", all, err)
	}
	gate, err := r.memory.Search("Gate")
	if err != nil || len(gate) != 1 {
		t.Fatal(gate, err)
	}
	p.do("memory", "edit", map[string]any{"id": gate[0].ID, "title": "Door", "body": "KESTREL42 unlocks it.", "kind": "fact", "seen": gate[0].Changed})
	if gate, err = r.memory.Search("Door"); err != nil || len(gate) != 1 {
		t.Fatal(gate, err)
	}
	p.do("memory", "delete", map[string]any{"id": gate[0].ID, "seen": gate[0].Changed})
	since := r.lastForgotten()
	p.do("copies", "restore", map[string]any{"id": all[0].ID})
	r = next(t, starts)
	p, _ = p.again()
	p.shows("that it stays forgotten", func(f frame) bool {
		return strings.Contains(strings.Join(f.Notices, " "), "What you have forgotten stays forgotten.")
	})
	kept, err := r.memory.Search("")
	if err != nil || len(kept) != 1 || kept[0].Title != "Harbour" || !r.lastForgotten().Equal(since) {
		t.Fatalf("%+v %v, forgotten at %v and not %v", kept, err, r.lastForgotten(), since)
	}
	if text := r.known("", "claude"); strings.Contains(text, "KESTREL42") || !strings.Contains(text, "Harbour") {
		t.Fatalf("an engine is told: %q", text)
	}
}
