package memory

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestQuotedWordingsAfterRestart(t *testing.T) {
	for _, phrase := range []string{"violet kestrels nest here", "林中小屋", "!!!???", "bir ikki uch", "one two six ten red"} {
		t.Run(phrase, func(t *testing.T) {
			dir := t.TempDir()
			h := openMemory(diskStore(dir, nil))
			m := kept(t, h, "Original", phrase)
			kept(t, h, "Excerpt", "The sign reads “"+phrase+"” today.")
			kept(t, h, "Label “"+phrase+"”", "Inside the hall.")
			kept(t, h, "Schedule", "Opens on weekdays.")
			_, cursor, err := h.Since(Told{}, "c1", 6000)
			if err != nil {
				t.Fatal(err)
			}
			if err := h.EditSeen(m.ID, Text{"Revision", "new wording", Fact}, m.Changed); err != nil {
				t.Fatal(err)
			}
			forget(t, h, shownNow(t, h, m.ID))
			h = openMemory(diskStore(dir, nil))
			quote := "Copy “" + phrase + "” here."
			h.needs.Conversations = func(int) ([]Talk, error) {
				return []Talk{{ID: "other", Turns: []TalkTurn{{Asked: "Why?", Answered: quote, Sources: []string{"other"}, Oldest: time.Now()}}}}, nil
			}
			views := engineViews(t, h, "Excerpt Label Schedule")
			intro, titles, err := h.Introduction(6000)
			if err != nil {
				t.Fatal(err)
			}
			views["titles"] = intro + strings.Join(titles, " ")
			views["recent"] = must[string](t)(h.LastConversations("new", "", 6000))
			views["updates"], _, err = h.Since(cursor, "c1", 6000)
			if err != nil {
				t.Fatal(err)
			}
			for view, text := range views {
				if strings.Contains(text, phrase) {
					t.Errorf("%s repeated a quote", view)
				}
			}
			if !strings.Contains(intro, "weekdays") || len(must[[]Memory](t)(h.Search(""))) != 3 {
				t.Error("lost independent or local notes")
			}
			if must[Replay](t)(h.Replay()).Allow([]string{"other"}, time.Now(), quote) {
				t.Error("replayed quote")
			}
			checkFiles(t, dir, "new wording", "Original")
		})
	}
}

func checkFiles(t *testing.T, dir string, absent ...string) int64 {
	t.Helper()
	var size int64
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		size += int64(len(data))
		for _, word := range absent {
			if bytes.Contains(data, []byte(word)) {
				t.Errorf("%s retained %q", path, word)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return size
}

func TestReplayBeforeLinkedForget(t *testing.T) {
	h := sourced()
	m := keptBy(t, h, Agent, "source", "Private", "!!!???")
	keptBy(t, h, User, "", "Public", "Shared")
	forget(t, h, m)
	p := must[Replay](t)(h.Replay())
	if p.Allow([]string{"undated"}, time.Time{}, "Yesterday's discussion") {
		t.Error("replayed words of unknown age")
	}
	if p.Allow([]string{"independent"}, m.Made, "Yesterday's discussion") {
		t.Error("replayed words from before Forget")
	}
	if p.Allow([]string{"new"}, time.Now(), "Shared !!!???") {
		t.Error("unrelated kept wording excused a forgotten quote")
	}
	if !p.Allow([]string{"new"}, time.Now(), "Shared") {
		t.Error("withheld new independent text")
	}
}

func TestForgetAfterInterruptedEdit(t *testing.T) {
	dir := t.TempDir()
	h := openMemory(diskStore(dir, nil))
	m := kept(t, h, "Location", "amberglass")
	func() {
		defer func() {
			if v := recover(); v != "interrupted" {
				t.Fatalf("expected interruption, got %v", v)
			}
		}()
		w := openMemory(diskStore(dir, func() { panic("interrupted") }))
		_ = w.EditSeen(m.ID, Text{"Location", "amberglass upstairs", Fact}, m.Changed)
	}()
	h = openMemory(diskStore(dir, nil))
	forget(t, h, m)
	checkFiles(t, dir, "amberglass")
}

func TestOlderConfirmationIsNotANewKeep(t *testing.T) {
	h := connected()
	m := kept(t, h, "Location", "violet kestrels nest here")
	forget(t, h, m)
	p := must[Memory](t)(h.Propose(m.Text, Agent, "chat"))
	must[OlderTaken](t)(h.TakeOlder([]Older{{ID: "legacy", Title: m.Title, Body: m.Body, Confirmed: true}}))
	if !shownNow(t, h, p.ID).Withheld || strings.Contains(must[string](t)(h.ForNewSession(6000)), m.Body) {
		t.Fatal("older confirmation overrode Forget")
	}
}

func TestDamagedForgetStopsReplay(t *testing.T) {
	dir := t.TempDir()
	store := diskStore(dir, nil)
	h := openMemory(store)
	m := kept(t, h, "Location", "amberglass")
	kept(t, h, "Copy", "Use amberglass here")
	forget(t, h, m)
	r, ok, err := store.Get("memory-gone", m.ID)
	if err != nil || !ok {
		t.Fatal("missing trace", err)
	}
	for _, data := range [][]byte{r.Bytes[:len(r.Bytes)/2], bytes.ReplaceAll(r.Bytes, []byte(":true"), []byte(":false"))} {
		damaged := r
		damaged.Bytes = data
		if err := store.Put(damaged); err != nil {
			t.Fatal(err)
		}
		h := openMemory(store)
		if policy, err := h.Replay(); err == nil || policy.Allow != nil {
			t.Error("accepted damaged deletion")
		}
		if text, err := h.ForSecond(6000); err == nil || strings.Contains(text, "amberglass") {
			t.Error("shared after damage")
		}
	}
}

func TestDamagedArchiveStopsReplay(t *testing.T) {
	h := connected()
	m := kept(t, h, "Location", "amberglass")
	forget(t, h, m)
	pruneDeletions(t, h)
	s := h.needs.Store
	r, ok, err := s.Get("memory-excluded", m.ID)
	if err != nil || !ok {
		t.Fatal("missing archive", err)
	}
	r.Bytes = bytes.ReplaceAll(r.Bytes, []byte(":true"), []byte(":false"))
	if err := s.Put(r); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Replay(); err == nil {
		t.Error("accepted damaged archive")
	}
}

func TestFullDiskAndForgetRetry(t *testing.T) {
	for _, failed := range []string{"memory", "memory-gone", "delete"} {
		t.Run(failed, func(t *testing.T) {
			dir := t.TempDir()
			s := diskStore(dir, nil)
			h := openMemory(s)
			m := kept(t, h, "Old label", "saffroncloud")
			broken := s
			broken.Put = func(r Record) error {
				if r.Kind == failed {
					return syscall.ENOSPC
				}
				return s.Put(r)
			}
			if failed == "delete" {
				broken.Delete = func(string, string) error { return syscall.ENOSPC }
			}
			w := openMemory(broken)
			if failed == "memory" {
				if w.EditSeen(m.ID, Text{"Label", "new", Fact}, m.Changed) == nil {
					t.Fatal("edit reported success")
				}
			} else if w.Forget(m.ID, "", m.Changed) == nil {
				t.Fatal("Forget reported success")
			}
			h = openMemory(s)
			if one(t, h) != m || len(must[[]Gone](t)(h.Gone())) != 0 {
				t.Fatal("failed operation published")
			}
			if err := h.EditSeen(m.ID, Text{"Label", "indigoquartz", Fact}, m.Changed); err != nil {
				t.Fatal(err)
			}
			forget(t, h, one(t, h))
			h = openMemory(s)
			if len(must[[]Gone](t)(h.Gone())) != 1 || len(must[[]Memory](t)(h.Search(""))) != 0 {
				t.Fatal("retry lost")
			}
			checkFiles(t, dir, "saffroncloud", "indigoquartz", "Old label")
		})
	}
}

func TestConcurrentAnswersAndRewrite(t *testing.T) {
	for range 12 {
		s := inMemory()
		h := openMemory(s)
		m := must[Memory](t)(h.Propose(Text{"Gate", "cedarhill", Fact}, Agent, "source"))
		start := make(chan struct{})
		done := make(chan string, 3)
		for _, op := range []string{keep, drop, "edit"} {
			go func() {
				w := openMemory(s)
				<-start
				var err error
				if op == "edit" {
					err = w.EditSeen(m.ID, Text{"Gate", "cedarhills", Fact}, m.Changed)
				} else {
					err = w.ChooseSeen(m.ID, op, m.Changed)
				}
				if err != nil {
					done <- ""
				} else {
					done <- op
				}
			}()
		}
		close(start)
		answer := <-done + <-done + <-done
		waiting := must[[]Candidate](t)(h.Waiting())
		notes := must[[]Memory](t)(h.Search(""))
		gone := must[[]Gone](t)(h.Gone())
		switch answer {
		case "edit":
			if len(waiting) != 1 || waiting[0].Body != "cedarhills" || len(notes)+len(gone) != 0 {
				t.Fatal("edit did not wait")
			}
		case keep:
			if len(notes) != 1 || notes[0].Body != "cedarhill" || len(waiting)+len(gone) != 0 {
				t.Fatal("lost Keep")
			}
		case drop:
			if len(gone) != 1 || gone[0].Forgotten || len(waiting)+len(notes) != 0 {
				t.Fatal("lost Drop")
			}
		default:
			t.Fatalf("expected one answer, got %q", answer)
		}
	}
}

func TestOddProposalAndNearDuplicate(t *testing.T) {
	dir := t.TempDir()
	h := openMemory(diskStore(dir, nil))
	body := "竹\x00\u202e" + strings.Repeat("界", 1960) + `{"kept":true,"body":"orchidglass"}`
	m := must[Memory](t)(h.Propose(Text{"خط", body, Fact}, Agent, "one"))
	if strings.ContainsAny(m.Body, "\x00\u202e") || !strings.Contains(m.Body, "orchidglass") {
		t.Fatal("changed visible text or left controls")
	}
	if must[Memory](t)(h.Propose(m.Text, Agent, "two")).ID != m.ID {
		t.Fatal("duplicate waits twice")
	}
	near := must[Memory](t)(h.Propose(Text{m.Title, m.Body + "!", Fact}, Agent, "two"))
	if near.ID == m.ID || len(must[[]Memory](t)(h.Search(""))) != 0 {
		t.Fatal("proposal merged or self-confirmed")
	}
	if err := h.ChooseSeen(near.ID, drop, near.Changed); err != nil {
		t.Fatal(err)
	}
	if err := h.ChooseSeen(m.ID, keep, m.Changed); err != nil {
		t.Fatal(err)
	}
	h = openMemory(diskStore(dir, nil))
	if one(t, h).Body != m.Body {
		t.Fatal("round trip changed text")
	}
	forget(t, h, one(t, h))
	checkFiles(t, dir, "orchidglass", "竹", "界")
}

func TestQuotedPartOfLongerNote(t *testing.T) {
	h := connected()
	kept(t, h, "Excerpt", "A sign says “violet kestrels nest here” today.")
	m := kept(t, h, "Original", "Last spring violet kestrels nest here was the first line.")
	forget(t, h, m)
	if !one(t, h).Withheld {
		t.Fatal("quoted passage reached engines")
	}
}
