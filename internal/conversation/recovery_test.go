package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestUnreadableQueueStaysIntact(t *testing.T) {
	for _, raw := range []string{"[", "null", `[{"id":"w","body":null}]`, `[{"id":"w","body":{"text":"x","who":"unknown"}}]`, `[{"id":"w","body":{"text":"x"}},{"id":"w","body":{"text":"y"}}]`} {
		s := memoryStore()
		must(t, s.Save(Record{Kind: "waiting", Key: "c", Data: []byte(raw)}))
		h := connected(Needs{Store: s})
		if _, err := h.Waiting("c"); err == nil || err.Error() != "The waiting messages could not be read." {
			t.Errorf("read %q: %v", raw, err)
		}
		if _, err := h.wait(Message{Conversation: "c", Text: "next"}, false, false); err == nil {
			t.Error("accepted replacement")
		}
		_, err := h.wait(Message{Conversation: "other", Text: "healthy"}, false, false)
		must(t, err)
		r, _, _ := s.Load("waiting", "c")
		if string(r.Data) != raw {
			t.Errorf("overwrote %q", raw)
		}
		h.Close()
	}
}

func TestTwoHeadsCannotReplaceANewerQueue(t *testing.T) {
	s := memoryStore()
	a, b := connected(Needs{Store: s}), connected(Needs{Store: s})
	defer a.Close()
	defer b.Close()
	id, err := a.wait(Message{Conversation: "c", Text: "one"}, false, false)
	must(t, err)
	if texts(t, b, "c") != "one*" {
		t.Fatal("missing queue")
	}
	must(t, a.EditWaiting("c", id, "one", "changed"))
	if b.EditWaiting("c", id, "one", "late") == nil {
		t.Error("accepted stale edit")
	}
	restart := connected(Needs{Store: s})
	defer restart.Close()
	if got := texts(t, restart, "c"); got != "changed*" {
		t.Fatal(got)
	}
}

func TestHeadingCannotOverwriteAnotherConversation(t *testing.T) {
	s := memoryStore()
	h := connected(Needs{Store: s, Engine: scripted(Event{Kind: Finished})})
	defer h.Close()
	id := rest(t, h.Take(context.Background(), Message{Text: "original"}))[0].Conversation
	r, _, _ := s.Load("conversation", id)
	r.Key = "wrong"
	must(t, s.Save(r))
	if h.Rename("wrong", "renamed") == nil {
		t.Error("renamed a damaged heading")
	}
	c, err := h.Open(id)
	must(t, err)
	if c.Title != "original" {
		t.Fatal(c.Title)
	}
}

func TestSavedReplyWithRefusedSizeUpdate(t *testing.T) {
	s := memoryStore()
	save := s.Save
	writes := 0
	s.Save = func(r Record) error {
		if r.Kind == "conversation" {
			writes++
			if writes == 2 {
				return errors.New("disk")
			}
		}
		return save(r)
	}
	h := connected(Needs{Store: s, Engine: scripted(Event{Kind: TextPiece, Text: "kept"}, Event{Kind: Finished})})
	all := rest(t, h.Take(context.Background(), Message{Text: "one"}))
	h.Close()
	restart := connected(Needs{Store: s})
	defer restart.Close()
	if got := last(t, restart, all[0].Conversation); got.State != TurnFinished || got.Reply[0].Text != "kept" || all[len(all)-1].Kind != Finished {
		t.Fatalf("saved reply reported lost: %s", all[len(all)-1].Text)
	}
}

func TestRestartAtEveryRetryWrite(t *testing.T) {
	s := memoryStore()
	h := connected(Needs{Store: s, Engine: scripted(Event{Kind: Finished})})
	first := rest(t, h.Take(context.Background(), Message{Text: "retry me"}))[0]
	cut := last(t, h, first.Conversation)
	cut.CutOff, cut.State = true, TurnStopped
	must(t, h.keep(first.Conversation, cut))
	h.Close()
	var snapshots []Store
	snapshot := func() {
		copy := memoryStore()
		for _, kind := range []string{"turn", "conversation", "waiting"} {
			records, _ := s.List(kind)
			for _, r := range records {
				_ = copy.Save(r)
			}
		}
		snapshots = append(snapshots, copy)
	}
	snapshot()
	traced := s
	traced.Save = func(r Record) error { err := s.Save(r); snapshot(); return err }
	traced.Delete = func(kind, key string) error { err := s.Delete(kind, key); snapshot(); return err }
	h = connected(Needs{Store: traced, Engine: scripted(Event{Kind: TextPiece, Text: "reply"}, Event{Kind: Finished})})
	must(t, h.SendAgain(first.Conversation, first.Turn))
	free(t, h, first.Conversation)
	h.Close()
	for n, store := range snapshots {
		restart := connected(Needs{Store: store})
		c, err := restart.Open(first.Conversation)
		must(t, err)
		queue, err := restart.Waiting(c.ID)
		must(t, err)
		count := len(queue) + len(c.Turns) - 1
		if c.Turns[0].CutOff {
			count++
		}
		if count != 1 || len(queue) > 0 && !queue[0].Held {
			t.Errorf("after write %d: %d retry paths", n, count)
		}
		restart.Close()
	}
	t.Logf("%d restart positions", len(snapshots))
}

func TestLargeMultilingualReply(t *testing.T) {
	if testing.Short() {
		t.Skip("large stream and attachment list")
	}
	start := time.Now()
	const piece = "O‘zbekcha Ўзбекча Привет 👋\x00\x1b[31m\n"
	files := make([]File, 5000)
	for i := range files {
		files[i] = File{Path: "files/" + time.Unix(int64(i), 0).UTC().Format("150405")}
	}
	events := []Event{{Kind: Thinking, On: true, Text: piece}, {Kind: ActivityStep, Activity: Activity{Title: "Ўқиш", State: ActivityStarted}}}
	for range 20000 {
		events = append(events, Event{Kind: TextPiece, Text: piece})
	}
	events = append(events, Event{Kind: Failed, Text: "The connection closed."})
	s := memoryStore()
	h := connected(Needs{Store: s, Engine: scripted(events...)})
	text := strings.Repeat(piece, 20000) + "end"
	stream := h.Take(context.Background(), Message{Text: text, Files: files})
	var id string
	var got strings.Builder
	for e := range stream {
		id = e.Conversation
		if e.Kind == TextPiece {
			got.WriteString(e.Text)
		}
	}
	h.Close()
	restart := connected(Needs{Store: s})
	defer restart.Close()
	turn := last(t, restart, id)
	if turn.Text != text || len(turn.Files) != len(files) || len(turn.Reply) != 3 || turn.Reply[0].Thought != strings.TrimSpace(piece) || turn.Reply[1].Activity.State != ActivityFailed || turn.Reply[2].Text != got.String() || got.String() != strings.Repeat(piece, 20000) {
		t.Fatal("history differs from the stream")
	}
	found, err := restart.Find(context.Background(), "ўзбекча привет")
	must(t, err)
	if len(found) == 0 {
		t.Fatal("no match")
	}
	t.Logf("%d input bytes, %d files, 20000 pieces, save, reopen and search in %s", len(text), len(files), time.Since(start))
}

func TestRecoveryWaitsForProofOfDelivery(t *testing.T) {
	s := memoryStore()
	h := connected(Needs{Store: s, Engine: scripted(Event{Kind: Finished})})
	e := rest(t, h.Take(context.Background(), Message{Text: "one"}))[0]
	h.Close()
	body, _ := json.Marshal(written{Text: "one"})
	must(t, s.Save(Record{Kind: "waiting", Key: e.Conversation, Data: []byte(`[{"id":"` + e.Turn + `","body":` + string(body) + `}]`)}))
	load := s.Load
	refused := true
	s.Load = func(kind, key string) (Record, bool, error) {
		if refused && kind == "conversation" {
			return Record{}, false, errors.New("disk")
		}
		return load(kind, key)
	}
	restart := connected(Needs{Store: s})
	defer restart.Close()
	if _, err := restart.Waiting(e.Conversation); err == nil {
		t.Error("unreadable delivery treated as unsent")
	}
	refused = false
	if got := texts(t, restart, e.Conversation); got != "" {
		t.Fatal(got)
	}
}

func TestFirstWriteAlreadyIdentifiesTheMessage(t *testing.T) {
	s := memoryStore()
	save := s.Save
	first := true
	var snapshot Store
	s.Save = func(r Record) error {
		if first {
			first = false
			snapshot = memoryStore()
			_ = snapshot.Save(r)
		}
		return save(r)
	}
	h := connected(Needs{Store: s, Engine: scripted(Event{Kind: Finished})})
	e := rest(t, h.Take(context.Background(), Message{Text: "first message", Files: []File{{Path: "one"}}}))[0]
	h.Close()
	restart := connected(Needs{Store: snapshot})
	defer restart.Close()
	list, err := restart.Conversations()
	must(t, err)
	if len(list) != 1 || list[0].ID != e.Conversation {
		t.Fatal("the first write cannot be found")
	}
	turn := last(t, restart, e.Conversation)
	if !turn.CutOff || turn.Text != "first message" || turn.ID != e.Turn || len(turn.Files) != 1 {
		t.Fatal(turn)
	}
}

func TestStopSurvivesTransientReadError(t *testing.T) {
	s := newStage()
	store := memoryStore()
	load := store.Load
	fail := false
	store.Load = func(kind, key string) (Record, bool, error) {
		if fail && kind == "waiting" {
			fail = false
			return Record{}, false, errors.New("disk")
		}
		return load(kind, key)
	}
	h := connected(Needs{Store: store, Engine: s.Engine})
	defer h.Close()
	stream := h.Take(context.Background(), Message{Text: "one"})
	first := until(t, stream, Progress)[0]
	id := first.Conversation
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	_, err := h.Queue(Message{Conversation: id, Text: "two"})
	must(t, err)
	fail = true
	h.StopTurn(id, first.Turn)
	rest(t, stream)
	h.Close()
	if got := texts(t, h, id); got != "two*" {
		t.Fatal(got)
	}
}

func TestDamagedTurnCannotReplaceItsNeighbor(t *testing.T) {
	store := memoryStore()
	h := connected(Needs{Store: store, Engine: scripted(Event{Kind: Finished})})
	defer h.Close()
	e := rest(t, h.Take(context.Background(), Message{Text: "one"}))[0]
	id := e.Conversation
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "two"}))
	wrong := last(t, h, id)
	key := id + "." + wrong.ID
	wrong.ID = e.Turn
	wrong.CutOff = true
	data, err := json.Marshal(wrong)
	must(t, err)
	must(t, store.Save(Record{Kind: "turn", Key: key, Data: data}))
	if _, err := h.Open(id); err == nil {
		t.Error("wrong turn under heading")
	}
	if h.ModeMoved(id, "plan") {
		t.Error("mode change overwrote a different turn")
	}
	r, _, _ := store.Load("turn", id+"."+e.Turn)
	if !strings.Contains(string(r.Data), `"text":"one"`) {
		t.Fatal("lost first message")
	}
}

func TestFailedCleanupLeavesAReadableHistory(t *testing.T) {
	s := memoryStore()
	save := s.Save
	refuse := false
	s.Save = func(r Record) error {
		if refuse && r.Kind == "conversation" {
			return errors.New("disk")
		}
		return save(r)
	}
	h := connected(Needs{Store: s, Engine: scripted(Event{Kind: Finished})})
	id := rest(t, h.Take(context.Background(), Message{Text: "old"}))[0].Conversation
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "next"}))
	rest(t, h.Take(context.Background(), Message{Text: "new"}))
	h.Close()
	refuse = true
	if _, err := h.book.MakeRoom(1, func(string) bool { return false }); err == nil {
		t.Fatal("no cleanup failure")
	}
	restart := connected(Needs{Store: s})
	defer restart.Close()
	c, err := restart.Open(id)
	must(t, err)
	if len(c.Turns) != 2 || c.Turns[0].Text != "old" {
		t.Fatal(c.Turns)
	}
}

func TestRefusedDeletionKeepsHistoryReadable(t *testing.T) {
	s := memoryStore()
	remove := s.Delete
	s.Delete = func(kind, key string) error {
		if kind == "conversation" {
			return errors.New("disk")
		}
		return remove(kind, key)
	}
	h := connected(Needs{Store: s, Engine: scripted(Event{Kind: Finished})})
	defer h.Close()
	id := rest(t, h.Take(context.Background(), Message{Text: "old"}))[0].Conversation
	if h.Delete(id) == nil {
		t.Fatal("deletion succeeded")
	}
	if got := last(t, h, id).Text; got != "old" {
		t.Fatal(got)
	}
}

func TestManyWaitingMessagesSurviveRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated queue writes")
	}
	start := time.Now()
	s := newStage()
	store := memoryStore()
	h := connected(Needs{Store: store, Engine: s.Engine})
	stream := h.Take(context.Background(), Message{Text: "first"})
	first := until(t, stream, Progress)[0]
	id := first.Conversation
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	const count = 500
	ids := make([]string, count)
	for i := range ids {
		var err error
		ids[i], err = h.Queue(Message{Conversation: id, Text: "Навбат 👋"})
		must(t, err)
	}
	h.StopTurn(id, first.Turn)
	rest(t, stream)
	h.Close()
	restart := connected(Needs{Store: store})
	defer restart.Close()
	waiting, err := restart.Waiting(id)
	must(t, err)
	if len(waiting) != count {
		t.Fatal(len(waiting))
	}
	for i, w := range waiting {
		if w.ID != ids[i] || !w.Held || w.Text != "Навбат 👋" {
			t.Fatal(i)
		}
	}
	t.Logf("%d queued, stopped and reopened in %s", count, time.Since(start))
}

func TestQueueRejectsAnotherHeadsEditDuringAWrite(t *testing.T) {
	s := memoryStore()
	a := connected(Needs{Store: s})
	defer a.Close()
	id, err := a.wait(Message{Conversation: "c", Text: "first"}, false, false)
	must(t, err)
	read, resume := make(chan struct{}), make(chan struct{})
	paused := s
	paused.Load = func(kind, key string) (Record, bool, error) {
		r, found, err := s.Load(kind, key)
		if kind == "waiting" && read != nil {
			close(read)
			<-resume
			read = nil
		}
		return r, found, err
	}
	b := connected(Needs{Store: paused})
	defer b.Close()
	done := make(chan error, 1)
	go func() { done <- b.EditWaiting("c", id, "first", "late") }()
	<-read
	must(t, a.EditWaiting("c", id, "first", "newer"))
	close(resume)
	if <-done == nil {
		t.Fatal("stale edit succeeded")
	}
	if got := texts(t, a, "c"); got != "newer" {
		t.Fatal(got)
	}
}

func TestTwoVoicesAtEveryCheckpoint(t *testing.T) {
	d := newDuo()
	original := d.Store
	var snapshots []Store
	d.Store.Save = func(r Record) error {
		if err := original.Save(r); err != nil {
			return err
		}
		snapshot := memoryStore()
		for _, kind := range []string{"conversation", "turn"} {
			records, _ := original.List(kind)
			for _, record := range records {
				_ = snapshot.Save(record)
			}
		}
		snapshots = append(snapshots, snapshot)
		return nil
	}
	h := quick(d.Needs)
	stream, id, lead, second := d.begun(t, h, "both")
	lead.says <- Event{Kind: TextPiece, Text: "lead"}
	second.says <- Event{Kind: TextPiece, Text: "adviser"}
	eventually(t, "both partial replies", func() bool {
		one := saved(t, original, id)
		return len(one.Reply) == 1 && len(one.SecondReply.Reply) == 1
	})
	second.says <- Event{Kind: Finished}
	eventually(t, "adviser finished", func() bool { return saved(t, original, id).SecondReply.State == TurnFinished })
	lead.says <- Event{Kind: Finished}
	rest(t, stream)
	h.Close()
	var sawLead, sawSecond, finished bool
	for i, s := range snapshots {
		one := saved(t, s, id)
		r := one.SecondReply
		if one.Text != "both" || one.Facts.Model != "A1" || r == nil || r.Facts.Model != "B1" {
			t.Fatalf("wrong speakers at write %d", i+1)
		}
		if len(one.Reply) > 0 {
			sawLead = true
		}
		if len(r.Reply) > 0 {
			sawSecond = true
		}
		if sawLead && spoken(one.Reply) != "lead" || sawSecond && spoken(r.Reply) != "adviser" || finished && r.CutOff {
			t.Fatalf("reply lost or misattributed at write %d", i+1)
		}
		finished = r.State == TurnFinished
	}
	if !sawLead || !sawSecond || !finished {
		t.Fatal("missing checkpoint")
	}
	t.Logf("%d two-model restart positions", len(snapshots))
}
