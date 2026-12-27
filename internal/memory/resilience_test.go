package memory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func openMemory(s Store) *Head {
	h := New()
	h.Connect(Needs{Store: s})
	return h
}

func TestConcurrentWindows(t *testing.T) {
	s := inMemory()
	m := kept(t, openMemory(s), "Port", "8080")
	get := s.Get
	s.Get = func(kind, key string) (Record, bool, error) {
		r, ok, err := get(kind, key)
		time.Sleep(time.Millisecond)
		return r, ok, err
	}
	var wg sync.WaitGroup
	results := make(chan error, 4)
	start := make(chan struct{})
	for i := range 4 {
		h := openMemory(s)
		wg.Go(func() {
			<-start
			results <- h.EditSeen(m.ID, Text{"Port", fmt.Sprint(9000 + i), Fact}, m.Changed)
			if err := h.Tell("", fmt.Sprint(i), false); err != nil {
				t.Error(err)
			}
			if _, err := h.Propose(Text{"Host", "local", Fact}, Agent, ""); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		}
	}
	h := openMemory(s)
	if wins != 1 || len(must[[]Step](t)(h.History(m.ID))) != 3 || len(must[[]Hidden](t)(h.NotTold())) != 4 || len(must[[]Candidate](t)(h.Waiting())) != 1 {
		t.Fatalf("%d edits succeeded on one revision or a concurrent choice was lost", wins)
	}
}

func TestDamagedRecords(t *testing.T) {
	s := inMemory()
	h := openMemory(s)
	good := kept(t, h, "Port", "8080")
	bad := kept(t, h, "Host", "local")
	r, _, _ := s.Get("memory", bad.ID)
	for _, data := range [][]byte{r.Bytes[:len(r.Bytes)/2], []byte(fmt.Sprintf(`{"id":%q,"kept":true}`, r.Key)), bytes.Replace(r.Bytes, []byte("local"), []byte("other"), 1)} {
		damaged := r
		damaged.Bytes = data
		if err := s.Put(damaged); err != nil {
			t.Fatal(err)
		}
		found, err := h.Search("")
		if err == nil || len(found) != 1 || found[0].ID != good.ID {
			t.Error("damaged note reached search", err)
		}
		if h.EditSeen(r.Key, good.Text, bad.Changed) == nil || h.Forget(r.Key, "", bad.Changed) == nil {
			t.Error("damaged note changed")
		}
		if now, ok, _ := s.Get(r.Kind, r.Key); !ok || !bytes.Equal(now.Bytes, data) {
			t.Error("damaged record lost")
		}
	}
	list := s.List
	s.List = func(kind string) ([]Record, error) {
		if kind != "memory" {
			return list(kind)
		}
		all, _ := list(kind)
		return all, errors.New("broken\n{\"path\":\"private\"}")
	}
	if text, err := openMemory(s).ForNewSession(3000); err == nil || strings.ContainsAny(err.Error(), "\n{") || !strings.Contains(text, good.Body) {
		t.Error("partial read lost data or exposed diagnostics", err)
	}
}

func TestDamagedSharing(t *testing.T) {
	for _, data := range []string{"", "[", "[{}]"} {
		s := inMemory()
		if err := s.Put(Record{Kind: toldKind, Key: toldKey, Bytes: []byte(data)}); err != nil {
			t.Fatal(err)
		}
		h := openMemory(s)
		if _, err := h.NotTold(); err == nil || h.Tell("reader", "author", true) == nil {
			t.Error("damaged choices were accepted", data)
		}
	}
}

func TestPriorityAndToolBudget(t *testing.T) {
	h := connected()
	kept(t, h, "Quartz", strings.Repeat("x", 92))
	kept(t, h, "Other", "quartz")
	f := must[Found](t)(h.Recall("quartz", 120))
	if len(f.Memories) != 1 || f.Memories[0].Title != "Quartz" {
		t.Error("omission message displaced the best match", f.Text)
	}
	h = connected()
	for i := range 4 {
		kept(t, h, fmt.Sprintf("Quartz%d", i), strings.Repeat("界", 1975))
	}
	var reply struct {
		Result struct{ Content []struct{ Text string } }
	}
	raw := asked(t, h, "tools/call", `{"name":"memory_recall","arguments":{"question":"quartz"}}`)
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(reply.Result.Content[0].Text); n > 6000 || n == 0 {
		t.Error("tool characters", n)
	}
	h = connected()
	kept(t, h, "Lines", "a"+strings.Repeat("\n", 1998)+"z")
	if !strings.Contains(asked(t, h, "tools/call", `{"name":"memory_recall","arguments":{"question":"lines"}}`), "[fact] Lines") {
		t.Error("valid note cannot be recalled")
	}
}

func TestProjectLock(t *testing.T) {
	s := inMemory()
	h := New()
	h.Connect(Needs{Store: s, Lock: func() (func(), error) { return nil, errors.New("private") }})
	if _, err := h.Propose(Text{"Port", "8080", Fact}, User, ""); err == nil || strings.Contains(err.Error(), "private") || len(must[[]Candidate](t)(h.Waiting())) != 0 {
		t.Fatal("change without lock", err)
	}
	var mu sync.Mutex
	lock := func() (func(), error) { mu.Lock(); return mu.Unlock, nil }
	var wg sync.WaitGroup
	for i := range 4 {
		w := New()
		w.Connect(Needs{Store: s, Lock: lock})
		wg.Go(func() {
			if err := w.Tell("", fmt.Sprint(i), false); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(must[[]Hidden](t)(h.NotTold())) != 4 {
		t.Fatal("missing choice")
	}
}

func TestDamagedImportAndDeletion(t *testing.T) {
	s := inMemory()
	h := openMemory(s)
	old := []Older{{ID: "one", Title: "Port", Body: "8080", Confirmed: true}}
	must[OlderTaken](t)(h.TakeOlder(old))
	m := one(t, h)
	if err := s.Put(Record{Kind: "memory-gone", Key: m.ID, Bytes: []byte("{")}); err != nil {
		t.Fatal(err)
	}
	if h.Forget(m.ID, "", m.Changed) == nil {
		t.Fatal("overwrote a damaged deletion")
	}
	if err := s.Delete("memory-gone", m.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(olderKind, olderKey); err != nil {
		t.Fatal(err)
	}
	kept(t, h, "Host", "local")
	must[Memory](t)(h.Propose(Text{"Cache", "remote", Fact}, Agent, ""))
	if err := s.Put(Record{Kind: "memory", Key: m.ID, Bytes: []byte("{")}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.TakeOlder(old); err == nil {
		t.Fatal("damaged import overwritten")
	}
	if r, _, _ := s.Get("memory", m.ID); string(r.Bytes) != "{" {
		t.Fatal("lost damaged record")
	}
}

func TestUnreadableExclusionsWithholdContext(t *testing.T) {
	s := inMemory()
	h := openMemory(s)
	kept(t, h, "Port", "8080")
	if err := s.Put(Record{Kind: "memory-excluded", Key: "old", Bytes: []byte("{")}); err != nil {
		t.Fatal(err)
	}
	if text, err := h.ForNewSession(3000); err == nil || strings.Contains(text, "8080") {
		t.Fatal(text, err)
	}
	if policy, err := h.Replay(); err == nil || policy.Allow != nil {
		t.Fatal("unsafe replay")
	}
}
