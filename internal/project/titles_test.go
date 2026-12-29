//go:build unix

package project

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// titled is asked about traces and lines as earlier versions wrote them, with the title.
var titled = []Stay{
	{Kind: "gone", Removes: "note",
		Tells: func(record []byte) bool { return strings.HasPrefix(string(record), "title: ") },
		Lines: func(l Line) bool {
			return l.Kind == "note" && strings.HasPrefix(l.Here, "The note “") && !strings.HasSuffix(l.Here, "dropped.")
		}},
	{Kind: "long gone", Removes: "note"},
}

func trace(t *testing.T, p *Project, kind, key, text string) {
	t.Helper()
	requireOK(t, p.Put(Record{Kind: kind, Key: key, Bytes: []byte(text)}))
}

func cleanTitles(t *testing.T, p *Project) Cleaned {
	t.Helper()
	did, err := p.CleanCopies(context.Background(), titled...)
	requireOK(t, err)
	return did
}

func logNote(t *testing.T, p *Project, title, did string) {
	t.Helper()
	requireOK(t, p.Log(Line{Time: time.Unix(1700000000, 0), Kind: "note", Text: "A note was " + did, Here: "The note “" + title + "” was " + did}))
}

func gone(t *testing.T, state, word string) {
	t.Helper()
	if found := holding(t, state, word); len(found) != 0 {
		t.Errorf("%s is still in %q", word, found)
	}
}

// recordFile is the file of a record of this project.
func recordFile(t *testing.T, p *Project, kind, key string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	requireOK(t, err)
	for _, file := range files {
		if data, _ := os.ReadFile(file); strings.HasPrefix(string(data), `{"kind":"`+kind+`","key":"`+key+`"`) {
			return file
		}
	}
	t.Fatal("no such record")
	return ""
}

// An earlier version kept the title in the trace of a forgotten note, and copies from then
// have it. The trace here has no title any more, or became a record of another kind. A copy
// that comes back afterwards still knows that the note is gone.
func TestTitlesLeaveTheCopies(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	trace(t, p, "gone", "a", "title: "+rareWord)
	trace(t, p, "gone", "b", "title: "+rareWord)
	trace(t, p, "gone", "d", "dropped: SAXAUL")
	c := saveCopy(t, p)
	trace(t, p, "gone", "a", "no title")
	trace(t, p, "long gone", "b", "short")
	requireOK(t, p.Delete("gone", "b"))

	if did := cleanTitles(t, p); did.Copies != 1 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	gone(t, state, rareWord)
	if found := holding(t, state, "SAXAUL"); len(found) != 2 {
		t.Errorf("what tells nothing is only in %q", found)
	}
	requireOK(t, p.CheckCopy(c.ID))
	if now := copyNow(t, p, c.ID); now.Taken != 2 {
		t.Errorf("%d records went", now.Taken)
	}
	if did := cleanTitles(t, p); did.Copies != 0 || len(did.Left) != 0 {
		t.Errorf("once more: %+v", did)
	}
	_, err := p.RestoreCopy(c.ID, titled...)
	requireOK(t, err)
	short, err := p.List("gone")
	requireOK(t, err)
	long, err := p.List("long gone")
	requireOK(t, err)
	if len(short) != 2 || len(long) != 1 {
		t.Errorf("after the restore: %+v, %+v", short, long)
	}
}

// A copy that was not cleaned brings no title back, and what says that the note is gone is
// there afterwards, also when the trace in the copy has the later time.
func TestRestoreLeavesTitlesOut(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	for _, key := range []string{"a", "b"} {
		requireOK(t, p.Put(Record{Kind: "gone", Key: key, Bytes: []byte("title: " + rareWord), Time: time.Now().Add(time.Hour)}))
	}
	c := saveCopy(t, p)
	trace(t, p, "gone", "a", "no title")
	trace(t, p, "long gone", "b", "short")
	requireOK(t, p.Delete("gone", "b"))
	_, err := p.RestoreCopy(c.ID, titled...)
	requireOK(t, err)
	gone(t, p.home, rareWord)
	if one, there, err := p.Get("gone", "a"); err != nil || !there || string(one.Bytes) != "no title" {
		t.Errorf("nothing says any more that it is gone: %+v, %v", one, err)
	}
	if _, there, err := p.Get("long gone", "b"); err != nil || !there {
		t.Error("nothing says any more that the other one is gone", err)
	}
}

// While the note is here it is not forgotten, so its older trace in a copy stays. Without it
// a restore of that copy would not know that the note was gone then.
func TestTraceOfANoteThatIsHereStays(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	trace(t, p, "gone", "a", "title: "+rareWord)
	saveCopy(t, p)
	trace(t, p, "gone", "a", "no title")
	putNote(t, p, "a", "here again")
	if did := cleanTitles(t, p); did.Copies != 0 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
}

// When the trace here cannot be read, or still tells the title itself, that of the copy
// stays, because it can be needed. The copy is named, and what else has to go goes.
func TestTitleThatHasToStayIsNamed(t *testing.T) {
	for _, damaged := range []bool{true, false} {
		for _, kind := range []string{"gone", "long gone"} {
			if !damaged && kind == "long gone" {
				continue // it has no title
			}
			t.Run(fmt.Sprint(damaged, " ", kind), func(t *testing.T) {
				state := t.TempDir()
				p := openIn(t, state, t.TempDir())
				trace(t, p, "gone", "a", "title: SAXAUL")
				putNote(t, p, "b", rareWord)
				c := saveCopy(t, p)
				saveCopy(t, openIn(t, state, t.TempDir())) // it has nothing of it
				if kind == "long gone" {
					requireOK(t, p.Delete("gone", "a"))
					trace(t, p, kind, "a", "short")
				}
				if damaged {
					requireOK(t, os.WriteFile(recordFile(t, p, kind, "a"), []byte("{"), 0o600))
				}
				named := func(did Cleaned, copies int) {
					t.Helper()
					if did.Copies != copies || len(did.Left) != 1 || did.Left[0].ID != c.ID || !did.Left[0].Holds || did.Left[0].Why == "" || did.Left[0].Name != p.Name {
						t.Errorf("%+v", did)
					}
				}
				named(cleanTitles(t, p), 0)
				forget(t, p, "b")
				named(cleanTitles(t, p), 1)
				gone(t, state, rareWord)
				requireOK(t, p.CheckCopy(c.ID))
				if !damaged {
					return
				}
				// The copy heals the trace. When that has no title any more, the rest goes.
				_, err := p.RestoreCopy(c.ID, titled...)
				requireOK(t, err)
				if one, _, err := p.Get("gone", "a"); err != nil || string(one.Bytes) != "title: SAXAUL" {
					t.Errorf("not healed: %+v, %v", one, err)
				}
			})
		}
	}
}

// A copy can say of a note that it is gone when nothing here does: it was carried here, or what
// was kept here is lost. It is the only one that knows it, so it is named and stays.
func TestTitleThatOnlyACopyHasIsNamed(t *testing.T) {
	state, folder := t.TempDir(), t.TempDir()
	p := openIn(t, state, folder)
	trace(t, p, "gone", "a", "title: "+rareWord)
	c := saveCopy(t, p)
	other := openIn(t, state, t.TempDir()) // for this one it is of no concern
	if did := cleanTitles(t, other); len(did.Left) != 0 {
		t.Errorf("the other project: %+v", did)
	}
	requireOK(t, os.RemoveAll(p.home))
	p = openIn(t, state, folder)
	if did := cleanTitles(t, p); did.Copies != 0 || len(did.Left) != 1 || did.Left[0].ID != c.ID || !did.Left[0].Holds {
		t.Errorf("%+v", did)
	}
	// Brought back, its trace can lose the title, and then the copy does too.
	_, err := p.RestoreCopy(c.ID, titled...)
	requireOK(t, err)
	trace(t, p, "gone", "a", "no title")
	if did := cleanTitles(t, p); did.Copies != 1 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	gone(t, state, rareWord)
}

// A trace that was damaged already when the copy was saved may have the title in it. The one
// here is whole and takes its place.
func TestDamagedTraceLeavesTheCopies(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	trace(t, p, "gone", "a", "title: "+rareWord)
	file := recordFile(t, p, "gone", "a")
	data, err := os.ReadFile(file)
	requireOK(t, err)
	requireOK(t, os.WriteFile(file, append(data, '!'), 0o600))
	saveCopy(t, p)
	requireOK(t, os.Remove(file))
	trace(t, p, "gone", "a", "no title")
	if did := cleanTitles(t, p); did.Copies != 1 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	gone(t, state, rareWord)
}

// A copy whose trace, or whose journal, cannot be read is named: nobody can tell what is in it.
func TestCopyThatCannotBeAskedIsNamed(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	noise := make([]byte, 4<<10) // it cannot be packed smaller, so most of the copy is this
	rand.Read(noise)
	trace(t, p, "gone", "a", "title: "+rareWord+string(noise))
	record := saveCopy(t, p)
	trace(t, p, "gone", "a", "no title")
	data, err := os.ReadFile(copyFile(state, record))
	requireOK(t, err)
	data[len(data)/2] ^= 0xff // in the only large file
	requireOK(t, os.WriteFile(copyFile(state, record), data, 0o600))
	did := cleanTitles(t, p)
	if did.Copies != 0 || len(did.Left) != 1 || did.Left[0].ID != record.ID || did.Left[0].Why == "" {
		t.Errorf("%+v", did)
	}

	requireOK(t, p.RemoveCopy(record.ID))
	logNote(t, p, rareWord, "kept.")
	journal := saveCopy(t, p)
	data, err = os.ReadFile(copyFile(state, journal))
	requireOK(t, err)
	changed := repack(t, data, func(name, text string) (string, string) {
		if name == "journal.jsonl" {
			text = strings.Replace(text, "A note", "A n0te", 1) // it does not fit what the copy says of it
		}
		return name, text
	})
	requireOK(t, os.WriteFile(copyFile(state, journal), changed, 0o600))
	did = cleanTitles(t, p)
	if did.Copies != 0 || len(did.Left) != 1 || did.Left[0].ID != journal.ID || !did.Left[0].Holds {
		t.Errorf("%+v", did)
	}
	if now, _ := os.ReadFile(copyFile(state, journal)); !bytes.Equal(now, changed) {
		t.Error("a damaged copy was written anew and looks whole now")
	}
}

// The names go out of the lines of the journal, here and in the copies. All else in it stays.
func TestTitlesLeaveTheJournal(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	awkward := `"` + rareWord + `\" {"here":"x"} \n <b> ü – \`
	logNote(t, p, awkward, "kept.")
	logNote(t, p, "SAXAUL", "dropped.")
	requireOK(t, p.Log(Line{Kind: "work", Text: "Work.", Here: "The note “KESTREL” is no title here"}))
	requireOK(t, p.Log(Line{Kind: "note", Text: "No names."}))
	f, err := os.OpenFile(p.journal.File, os.O_WRONLY|os.O_APPEND, 0)
	requireOK(t, err)
	_, err = f.WriteString("\n{\"time\":\"2026-01-01T00:00:00Z\",\"kind\":\"note\",\"here\":\"The note “CUT\n" +
		`{ "kind" : "note", "more": {"here": "MARTEN"}, "here" : "The note “` + rareWord + `” was forgotten.", "text":"Other.", "time":"2026-01-01T00:00:00Z"}`)
	requireOK(t, errors.Join(err, f.Close()))
	before, err := p.LastLines(99)
	requireOK(t, err)
	if len(before) != 5 || !strings.Contains(before[0].Here, awkward) {
		t.Fatalf("%+v", before)
	}
	c := saveCopy(t, p)
	cleaned, err := p.SaveCopy()
	requireOK(t, err)

	did := cleanTitles(t, p) // nothing is forgotten here
	if did.Copies != 2 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	gone(t, state, rareWord)
	for _, word := range []string{"SAXAUL", "KESTREL", "CUT", "MARTEN"} {
		if found := holding(t, state, word); len(found) != 3 {
			t.Errorf("%s is only in %q", word, found)
		}
	}
	same := func() {
		t.Helper()
		after, err := p.LastLines(99)
		requireOK(t, err)
		want := append([]Line(nil), before...)
		want[0].Here, want[4].Here = "", ""
		for i := range min(len(after), len(want)) {
			if after[i] != want[i] {
				t.Errorf("line %d is %+v, it should be %+v", i, after[i], want[i])
			}
		}
		if len(after) < len(want) {
			t.Errorf("%d lines", len(after))
		}
	}
	same()
	requireOK(t, p.CheckCopy(c.ID))
	if now := copyNow(t, p, c.ID); now.Taken != 0 || now.TakenAt.IsZero() {
		t.Errorf("no record went, and it is said when: %+v", now)
	}
	whole, err := os.ReadFile(copyFile(state, c))
	requireOK(t, err)
	if did := cleanTitles(t, p); did.Copies != 0 || len(did.Left) != 0 {
		t.Errorf("again: %+v", did)
	}
	if again, _ := os.ReadFile(copyFile(state, c)); !bytes.Equal(whole, again) {
		t.Error("the second time changed it")
	}

	// The journal of a cleaned copy is as good as the one here.
	requireOK(t, os.Remove(p.journal.File))
	_, err = p.RestoreCopy(cleaned.ID, titled...)
	requireOK(t, err)
	same()
}

// A copy that was not cleaned brings no names back with its journal.
func TestRestoreLeavesNamesOutOfTheJournal(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	logNote(t, p, rareWord, "kept.")
	c := saveCopy(t, p)
	requireOK(t, os.Remove(p.journal.File))
	_, err := p.RestoreCopy(c.ID, titled...)
	requireOK(t, err)
	gone(t, p.home, rareWord)
	if lines, err := p.LastLines(9); err != nil || len(lines) != 2 || lines[0].Text != "A note was kept." {
		t.Errorf("%+v, %v", lines, err)
	}
}

// Another Marshal appends to the journal all the time while it is cleaned. No line of it is
// refused, lost or torn, and copies that are saved meanwhile have no names either.
func TestJournalIsCleanedBesideOneThatAppends(t *testing.T) {
	state, folder := t.TempDir(), t.TempDir()
	p, other := openIn(t, state, folder), openIn(t, state, folder)
	const each = 400
	for n := range each {
		logNote(t, p, fmt.Sprint(`"\`, rareWord, n), "kept.")
	}
	var others sync.WaitGroup
	for who := range 3 {
		others.Go(func() {
			for n := range each {
				l := Line{Kind: "note", Text: fmt.Sprintf("Line %d of %d.", n, who), Here: fmt.Sprint("dropped ", strings.Repeat("x", n))}
				if n%2 == 0 {
					l.Here = fmt.Sprint("The note “", rareWord, `"\`, n, "” was forgotten.")
				}
				if err := other.Log(l); err != nil {
					t.Error(err)
				}
			}
		})
	}
	others.Go(func() {
		for range 5 {
			if _, err := other.SaveCopy(); err != nil {
				t.Error(err)
			}
		}
	})
	ended := make(chan struct{})
	go func() { others.Wait(); close(ended) }()
	for runs := true; runs; {
		select {
		case <-ended:
			runs = false
		default:
		}
		if did := cleanTitles(t, p); len(did.Left) != 0 {
			t.Errorf("%+v", did)
		}
	}
	gone(t, state, rareWord)
	data, err := os.ReadFile(p.journal.File)
	requireOK(t, err)
	seen := map[string]int{}
	for line := range strings.SplitSeq(string(data), "\n") {
		var l struct{ Text, Here string }
		if line == "" {
			continue
		}
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			t.Fatalf("torn: %q", line)
		}
		var n, who int
		if _, err := fmt.Sscanf(l.Text, "Line %d of %d.", &n, &who); err == nil {
			seen[l.Text]++
			if n%2 == 1 && l.Here != fmt.Sprint("dropped ", strings.Repeat("x", n)) {
				t.Errorf("changed: %q", line)
			}
		} else {
			seen["kept"]++
		}
	}
	if len(seen) != 3*each+1 || seen["kept"] != each {
		t.Errorf("%d different lines, %d of the first ones", len(seen), seen["kept"])
	}
	for text, n := range seen {
		if text != "kept" && n != 1 {
			t.Errorf("%q is there %d times", text, n)
		}
	}
}

// The journal cannot be written: that is named, and the copies are cleaned all the same.
func TestJournalThatCannotBeCleanedIsNamed(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	logNote(t, p, "SAXAUL", "dropped.")
	requireOK(t, os.Chmod(p.journal.File, 0o400))
	if did := cleanTitles(t, p); len(did.Left) != 0 {
		t.Errorf("there was nothing to do: %+v", did)
	}
	requireOK(t, os.Chmod(p.journal.File, 0o600))
	logNote(t, p, rareWord, "kept.")
	c := saveCopy(t, p)
	for _, mode := range []os.FileMode{0o400, 0} {
		requireOK(t, os.Chmod(p.journal.File, mode))
		did := cleanTitles(t, p)
		if len(did.Left) != 1 || did.Left[0].ID != "" || did.Left[0].Name != p.Name || did.Left[0].Why == "" || did.Left[0].Holds != (mode == 0o400) {
			t.Errorf("%+v", did)
		}
	}
	if now := copyNow(t, p, c.ID); now.TakenAt.IsZero() {
		t.Error("the copy was not cleaned")
	}
	requireOK(t, os.Chmod(p.journal.File, 0o600))
	if did := cleanTitles(t, p); len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	gone(t, state, rareWord)
}

// Only the names in copies that may be cleaned are of concern. Those of another project that
// is kept here are its own. One that may be cleaned and cannot be is named.
func TestJournalsOfCopiesThatCannotBeCleaned(t *testing.T) {
	state := t.TempDir()
	p, other := openIn(t, state, t.TempDir()), openIn(t, state, t.TempDir())
	logNote(t, other, "SAXAUL", "kept.")
	theirs := saveCopy(t, other)
	logNote(t, p, rareWord, "kept.")
	linked, newer := saveCopy(t, p), saveCopy(t, p)
	to := filepath.Join(t.TempDir(), "copy")
	requireOK(t, os.Rename(copyFile(state, linked), to))
	requireOK(t, os.Symlink(to, copyFile(state, linked)))
	data, err := os.ReadFile(copyFile(state, newer))
	requireOK(t, err)
	requireOK(t, os.WriteFile(copyFile(state, newer), repack(t, data, func(name, text string) (string, string) {
		return name, strings.Replace(text, `{"form":1,`, `{"form":99,`, 1)
	}), 0o600))
	did := cleanTitles(t, p)
	if did.Copies != 0 || len(did.Left) != 2 {
		t.Fatalf("%+v", did)
	}
	for _, l := range did.Left {
		if l.ID != linked.ID && l.ID != newer.ID || !l.Holds {
			t.Errorf("%+v", l)
		}
	}
	if !copyNow(t, p, theirs.ID).TakenAt.IsZero() || len(holding(t, state, "SAXAUL")) != 2 {
		t.Error("the copy of the other project was changed")
	}
}

// What cut-off restores of earlier versions left has a journal too.
func TestTitlesLeaveWhatWasKeptAside(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	logNote(t, p, rareWord, "kept.")
	trace(t, p, "gone", "a", "title: "+rareWord)
	line, err := os.ReadFile(p.journal.File)
	requireOK(t, err)
	file := recordFile(t, p, "gone", "a")
	record, err := os.ReadFile(file)
	requireOK(t, err)
	rel, err := filepath.Rel(p.home, file)
	requireOK(t, err)
	writeIn(t, p.home, map[string]string{"aside-1/new/journal.jsonl": string(line), "aside-2/old/" + rel: string(record)})
	cleanTitles(t, p) // the trace here still tells
	if found := holding(t, state, rareWord); len(found) != 2 {
		t.Errorf("in %q", found)
	}
	trace(t, p, "gone", "a", "no title")
	if did := cleanTitles(t, p); did.Folders != 1 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	gone(t, state, rareWord)
}

// A journal that has names and cannot be written holds them, whoever looks at it: one that
// was kept aside, and one where only a part of a name is left, which looks like none.
func TestJournalThatStillHoldsNamesSaysSo(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	logNote(t, p, rareWord, "kept.")
	line, err := os.ReadFile(p.journal.File)
	requireOK(t, err)
	writeIn(t, p.home, map[string]string{"aside-1/new/journal.jsonl": string(line)})
	aside := filepath.Join(p.home, "aside-1", "new", "journal.jsonl")
	half := bytes.Replace(line, []byte("The note"), []byte("        "), 1)
	requireOK(t, os.WriteFile(p.journal.File, half, 0o600))
	for _, file := range []string{aside, p.journal.File} {
		requireOK(t, os.Chmod(file, 0o400))
	}
	did := cleanTitles(t, p)
	if len(did.Left) != 2 || !did.Left[0].Holds || !did.Left[1].Holds {
		t.Errorf("%+v", did)
	}
	for _, file := range []string{aside, p.journal.File} {
		requireOK(t, os.Chmod(file, 0o600))
	}
	if did := cleanTitles(t, p); did.Folders != 1 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	gone(t, p.home, rareWord)
}
