package project

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openIn(t *testing.T, dir, folder string) *Project {
	t.Helper()
	h := New()
	h.KeepIn(dir)
	p, err := h.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSavedAndFoundAgain(t *testing.T) {
	dir, folder := filepath.Join(t.TempDir(), "tree"), t.TempDir()
	p := openIn(t, dir, folder)
	at := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	for _, r := range []Record{
		{Kind: "turn", Key: "talk/2", Bytes: []byte("later"), Time: at.Add(time.Second)},
		{Kind: "turn", Key: "talk/1", Bytes: []byte("old"), Time: at},
		{Kind: "turn", Key: "talk/1", Bytes: []byte("line\n\x00\nline"), Time: at},
		{Kind: "turn", Key: "TALK/1", Bytes: nil, Time: at.Add(time.Minute)},
		{Kind: "turn", Key: "gone", Bytes: []byte("x")},
		{Kind: "conversation", Key: "talk", Bytes: []byte("title")},
	} {
		if err := p.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // the second time there is nothing left to delete
		if err := p.Delete("turn", "gone"); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		if err := p.Log(Line{Text: fmt.Sprintf("Line\n%d.", i), Kind: "test"}); err != nil {
			t.Fatal(err)
		}
		if i == 1 { // a crash in the middle of a line, and in the middle of a put
			f, _ := os.OpenFile(p.journal.File, os.O_WRONLY|os.O_APPEND, 0)
			f.WriteString("\n{\"time\":")
			f.Close()
			turns, _ := filepath.Glob(filepath.Join(p.records.Dir, "*"))
			os.WriteFile(filepath.Join(turns[0], ".new-1"), []byte("{"), 0o600)
			os.WriteFile(filepath.Join(turns[1], ".new-1"), []byte("{"), 0o600)
		}
	}

	again := openIn(t, dir, folder)
	if again.ID != p.ID || again.Name != filepath.Base(folder) {
		t.Errorf("reopened as %+v, was %+v", again, p)
	}
	turns, err := again.List("turn")
	if err != nil || len(turns) != 3 || turns[0].Key != "talk/1" || turns[1].Key != "talk/2" || turns[2].Key != "TALK/1" {
		t.Fatalf("turns: %+v, %v", turns, err)
	}
	r, found, err := again.Get("turn", "talk/1")
	if err != nil || !found || string(r.Bytes) != "line\n\x00\nline" || !r.Time.Equal(at) {
		t.Errorf("got %+v, %v, %v", r, found, err)
	}
	if _, found, err := again.Get("turn", "gone"); found || err != nil {
		t.Errorf("deleted record: %v, %v", found, err)
	}
	lines, err := again.LastLines(2)
	if err != nil || len(lines) != 2 || lines[0].Text != "Line 1." || lines[1].Text != "Line 2." {
		t.Errorf("journal: %+v, %v", lines, err)
	}
	if left, _ := os.ReadDir(folder); len(left) != 0 {
		t.Errorf("written into the user's folder: %v", left)
	}

	other := t.TempDir()
	openIn(t, dir, other)
	h := New()
	h.KeepIn(dir)
	recent, err := h.Recent()
	if err != nil || len(recent) != 2 || recent[0].Name != filepath.Base(other) || recent[1].Folder != p.Folder {
		t.Errorf("recent: %+v, %v", recent, err)
	}
}

func TestTwoHandlesAtOnce(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	const each = 20
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			h := New() // a head of its own: nothing in memory is common
			h.KeepIn(dir)
			p, err := h.Open(folder) // also the first opening happens at once
			if err != nil {
				t.Error(err)
				return
			}
			for n := range each {
				key := fmt.Sprintf("%d-%d", i, n)
				if err := p.Put(Record{Kind: "turn", Key: key, Bytes: []byte(key)}); err != nil {
					t.Error(err)
				}
				if err := p.Put(Record{Kind: "turn", Key: "same", Bytes: []byte(key)}); err != nil {
					t.Error(err)
				}
				if err := p.Log(Line{Text: key}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	p := openIn(t, dir, folder)
	if turns, err := p.List("turn"); err != nil || len(turns) != 2*each+1 {
		t.Errorf("%d records, %v", len(turns), err)
	}
	if lines, err := p.LastLines(1000); err != nil || len(lines) != 2*each {
		t.Errorf("%d journal lines, %v", len(lines), err)
	}
}

// What names something stays apart from what may go into a report.
func TestLineWithNames(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	if err := p.Log(Line{Text: "Review finished.", Kind: "review", Here: "Review of \"Paint the\nfence\" finished: 2 findings."}); err != nil {
		t.Fatal(err)
	}
	lines, err := p.LastLines(1)
	if err != nil || len(lines) != 1 || lines[0].Text != "Review finished." || lines[0].Here != "Review of \"Paint the fence\" finished: 2 findings." {
		t.Errorf("%+v, %v", lines, err)
	}
	if err := p.Log(Line{Here: "Only names"}); err == nil {
		t.Error("a line without a text was taken")
	}
}
