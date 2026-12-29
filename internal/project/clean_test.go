//go:build unix

package project

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const rareWord = "QARAQUM"

// goneNotes says what is forgotten as the root does it: a trace for each note that went.
var goneNotes = []Stay{{Kind: "gone", Removes: "note"}, {Kind: "last"}}

// holding lists every place below dir that has the word: a file, or a file in a copy, which
// is a ZIP and is unpacked for it. How a ZIP packs a short text depends on the version of Go:
// since 1.27 it can lie there readable, before that it did not. So a copy itself is listed
// only when the word is in its bytes and in none of its files.
func holding(t *testing.T, dir, word string) (files []string) {
	t.Helper()
	requireOK(t, filepath.WalkDir(dir, func(at string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(at)
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(dir, at)
		readable, before := bytes.Contains(data, []byte(word)), len(files)
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			z = &zip.Reader{} // no ZIP
		}
		for _, f := range z.File {
			in, err := f.Open()
			if err != nil {
				return err
			}
			data, err := io.ReadAll(in)
			in.Close()
			if err != nil {
				return err
			}
			if bytes.Contains(data, []byte(word)) {
				files = append(files, name+": "+f.Name)
			}
		}
		if readable && len(files) == before {
			files = append(files, name)
		}
		return nil
	}))
	return files
}

// forget does with a note what the memory does: first the trace, then the note goes.
func forget(t *testing.T, p *Project, key string) {
	t.Helper()
	requireOK(t, p.Put(Record{Kind: "gone", Key: key, Bytes: []byte("trace")}))
	requireOK(t, p.Delete("note", key))
}

func putNote(t *testing.T, p *Project, key, text string) {
	t.Helper()
	requireOK(t, p.Put(Record{Kind: "note", Key: key, Bytes: []byte(text)}))
}

func saveCopy(t *testing.T, p *Project) Copy {
	t.Helper()
	c, err := p.SaveCopy()
	requireOK(t, err)
	return c
}

func clean(t *testing.T, p *Project) Cleaned {
	t.Helper()
	did, err := p.CleanCopies(context.Background(), goneNotes...)
	requireOK(t, err)
	return did
}

// The words of a forgotten note are in no file any more: not in the copies the user saved,
// and not in the one that was saved by itself before a copy came back. What was said in a
// conversation stays, there and in the copies.
func TestForgottenWordsLeaveTheCopies(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	putNote(t, p, "a", "the gate opens with "+rareWord)
	putNote(t, p, "b", "kept")
	requireOK(t, p.Put(Record{Kind: "turn", Key: "one", Bytes: []byte("said: SAXAUL")}))
	first := saveCopy(t, p)
	saveCopy(t, p)
	safety, err := p.RestoreCopy(first.ID, goneNotes...)
	requireOK(t, err)
	if found := holding(t, state, rareWord); !safety.Safety || len(found) != 4 {
		t.Fatalf("before: %q", found)
	}

	forget(t, p, "a")
	did := clean(t, p)
	if found := holding(t, state, rareWord); len(found) != 0 {
		t.Errorf("the words are still in %q", found)
	}
	if found := holding(t, state, "SAXAUL"); len(found) != 4 {
		t.Errorf("the turn is only in %q", found)
	}
	if did.Copies != 3 || did.Folders != 0 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	if left, _ := filepath.Glob(filepath.Join(state, "copies", ".new-*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}

// packed gives the files of a copy by their names, each as it is packed and as it is.
func packed(t *testing.T, state string, c Copy) map[string]string {
	t.Helper()
	z, err := zip.OpenReader(copyFile(state, c))
	requireOK(t, err)
	defer z.Close()
	all := map[string]string{}
	for _, f := range z.File {
		raw, err := f.OpenRaw()
		requireOK(t, err)
		as, err := io.ReadAll(raw)
		requireOK(t, err)
		in, err := f.Open()
		requireOK(t, err)
		data, err := io.ReadAll(in)
		requireOK(t, err)
		in.Close()
		all[f.Name] = string(as) + "|" + string(data)
	}
	return all
}

func copyFile(state string, c Copy) string {
	return filepath.Join(state, "copies", c.ID+".marshal-copy")
}

func copyNow(t *testing.T, p *Project, id string) Copy {
	t.Helper()
	all, _, err := p.Copies()
	requireOK(t, err)
	at := slices.IndexFunc(all, func(c Copy) bool { return c.ID == id })
	if at < 0 {
		t.Fatalf("no copy %s", id)
	}
	return all[at]
}

// A cleaned copy is the same copy: whole, with all else in it as it was, and it can come
// back. It says how many records went, and when, and a second cleaning changes nothing.
func TestCleanedCopyIsStillACopy(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	putNote(t, p, "a", rareWord)
	putNote(t, p, "b", "kept")
	requireOK(t, p.Put(Record{Kind: "turn", Key: "a", Bytes: []byte("a turn with the key of the note")}))
	requireOK(t, p.Log(Line{Text: "A line."}))
	writeIn(t, p.home, map[string]string{"places/maps/one": "a map"})
	c, err := p.SaveCopy("maps", "missing")
	requireOK(t, err)
	before := packed(t, state, c)
	requireOK(t, os.Chmod(copyFile(state, c), 0o400))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed := p.CopiesChanged(ctx)
	forget(t, p, "a")
	start := time.Now()
	if did := clean(t, p); did.Copies != 1 || len(did.Left) != 0 {
		t.Fatalf("%+v", did)
	}
	select {
	case <-changed:
	case <-time.After(20 * time.Second):
		t.Error("the windows were not told")
	}

	requireOK(t, p.CheckCopy(c.ID))
	now := copyNow(t, p, c.ID)
	if now.Taken != 1 || now.TakenAt.Before(start) || !now.Made.Equal(c.Made) || !now.Same || now.Size >= c.Size {
		t.Errorf("%+v, it was %+v", now, c)
	}
	after := packed(t, state, c)
	manifest := after["manifest.json"]
	delete(before, "manifest.json")
	delete(after, "manifest.json")
	if len(before) != 5 || len(after) != 4 {
		t.Errorf("%d files, and %d before", len(after), len(before))
	}
	for name, data := range after {
		if before[name] != data {
			t.Errorf("%s has changed", name)
		}
	}
	// The turn has the same key as the note, so both had this name. One is left.
	if !strings.Contains(manifest, `"absent":["missing"]`) || strings.Count(manifest, "ca978112ca1bbdc") != 1 {
		t.Error(manifest)
	}
	if info, err := os.Stat(copyFile(state, c)); err != nil || info.Mode().Perm() != 0o400 {
		t.Error(info, err)
	}

	whole, err := os.ReadFile(copyFile(state, c))
	requireOK(t, err)
	if did := clean(t, p); did.Copies != 0 || len(did.Left) != 0 {
		t.Errorf("again: %+v", did)
	}
	if again, _ := os.ReadFile(copyFile(state, c)); !bytes.Equal(whole, again) {
		t.Error("the second time changed it")
	}

	putNote(t, p, "b", "changed")
	_, err = p.RestoreCopy(c.ID) // without a word about what stays
	requireOK(t, err)
	notes, err := p.List("note")
	requireOK(t, err)
	if len(notes) != 1 || string(notes[0].Bytes) != "kept" {
		t.Errorf("brought back: %+v", notes)
	}
}

// Nothing goes that is not gone: a note that is still here although there is a trace of
// it, and one without a trace.
func TestCleaningTakesOnlyWhatIsGone(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	for _, key := range []string{"here", "no trace"} {
		putNote(t, p, key, rareWord)
	}
	saveCopy(t, p)
	requireOK(t, p.Put(Record{Kind: "gone", Key: "here", Bytes: []byte("trace")}))
	requireOK(t, p.Put(Record{Kind: "gone", Key: "other", Bytes: []byte("trace")}))
	requireOK(t, p.Delete("note", "no trace"))
	if did := clean(t, p); did.Copies != 0 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	if found := holding(t, state, rareWord); len(found) != 3 {
		t.Errorf("only in %q", found)
	}
}

// A proposal that became part of a note leaves no trace of its own. A copy from while it
// waited has the words under its key. One that still waits here stays.
func TestWhatBecamePartOfItGoesToo(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	putNote(t, p, "a", "old")
	putNote(t, p, "taken", "for a: "+rareWord)
	putNote(t, p, "waits", "for a: SAXAUL")
	putNote(t, p, "other", "for b: KESTREL")
	saveCopy(t, p)
	requireOK(t, p.Delete("note", "taken"))
	requireOK(t, p.Delete("note", "other"))
	forget(t, p, "a")
	stays := []Stay{{Kind: "gone", Removes: "note", Within: func(record []byte) string {
		of, _, _ := strings.Cut(strings.TrimPrefix(string(record), "for "), ":")
		return of
	}}}
	did, err := p.CleanCopies(context.Background(), stays...)
	requireOK(t, err)
	if did.Copies != 1 || len(holding(t, state, rareWord)) != 0 {
		t.Errorf("%+v, still in %q", did, holding(t, state, rareWord))
	}
	if len(holding(t, state, "SAXAUL")) != 2 || len(holding(t, state, "KESTREL")) != 1 {
		t.Error("more went than what became part of the forgotten note")
	}
}

// Folders that an earlier version's cut-off restore left are cleaned in the same way.
func TestForgottenWordsLeaveWhatWasKeptAside(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	putNote(t, p, "a", rareWord)
	putNote(t, p, "b", "kept SAXAUL")
	live, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	requireOK(t, err)
	for _, file := range live {
		data, err := os.ReadFile(file)
		requireOK(t, err)
		rel, _ := filepath.Rel(p.home, file)
		dir := filepath.Dir(rel)
		writeIn(t, p.home, map[string]string{
			"aside-1/old/" + rel: string(data), "aside-1/new/" + rel: string(data), "aside-2/old/" + rel: string(data),
			"aside-1/old/" + dir + "/.new-1": rareWord,
		})
	}
	writeIn(t, p.home, map[string]string{"aside-3/old/records/x": "nothing to do"})
	forget(t, p, "a")
	if did := clean(t, p); did.Folders != 2 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}
	if found := holding(t, state, rareWord); len(found) != 0 {
		t.Errorf("still in %q", found)
	}
	if found := holding(t, state, "SAXAUL"); len(found) != 4 {
		t.Errorf("the other note is only in %q", found)
	}

	// One that cannot be changed is named.
	writeIn(t, p.home, map[string]string{"aside-3/old/" + strings.TrimPrefix(noteFile(t, p, "b"), p.home+"/"): rareWord})
	forget(t, p, "b")
	locked := filepath.Join(p.home, "aside-3", "old", "records")
	kinds, err := os.ReadDir(locked)
	requireOK(t, err)
	for _, k := range kinds {
		if k.IsDir() {
			dir := filepath.Join(locked, k.Name())
			requireOK(t, os.Chmod(dir, 0o500))
			t.Cleanup(func() { os.Chmod(dir, 0o700) })
		}
	}
	if did := clean(t, p); did.Folders != 2 || len(did.Left) != 1 || !did.Left[0].Holds || did.Left[0].ID != "" || did.Left[0].Made.IsZero() || did.Left[0].Why == "" {
		t.Errorf("%+v", did)
	}
}

// noteFile is the file of a note.
func noteFile(t *testing.T, p *Project, key string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	requireOK(t, err)
	for _, file := range files {
		if data, _ := os.ReadFile(file); strings.HasPrefix(string(data), `{"kind":"note","key":"`+key+`"`) {
			return file
		}
	}
	t.Fatal("no such note")
	return ""
}

// A cleaning can be cut off anywhere. Each copy is then the old one or the cleaned one,
// whole, and beside them can be what was not finished, which goes at the next start. The
// next cleaning does the rest, also when the forgotten note is long gone from here.
func TestCleaningThatWasCutOff(t *testing.T) {
	state, folder := t.TempDir(), t.TempDir()
	p := openIn(t, state, folder)
	putNote(t, p, "a", rareWord)
	putNote(t, p, "b", "asked about in each copy")
	copies := []Copy{saveCopy(t, p), saveCopy(t, p), saveCopy(t, p)}
	requireOK(t, p.Delete("note", "b"))
	forget(t, p, "a")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	asked := 0
	did, err := p.CleanCopies(ctx, Stay{Kind: "gone", Removes: "note", Within: func([]byte) string {
		if asked++; asked == 2 { // while the second one is looked at
			cancel()
		}
		return ""
	}})
	if !errors.Is(err, context.Canceled) || did.Copies != 2 {
		t.Fatalf("%+v, %v", did, err)
	}
	for _, c := range copies {
		requireOK(t, p.CheckCopy(c.ID))
	}
	if found := holding(t, state, rareWord); len(found) != 1 {
		t.Errorf("in %q", found)
	}

	// The program was killed: one is written to its half, another one has only not got its name.
	var whole []byte
	for _, c := range copies {
		if data, _ := os.ReadFile(copyFile(state, c)); len(data) > len(whole) {
			whole = data
		}
	}
	left := func() int {
		files, _ := filepath.Glob(filepath.Join(state, "copies", ".new-*"))
		return len(files)
	}
	writeIn(t, filepath.Join(state, "copies"), map[string]string{".new-1": string(whole[:len(whole)/2]), ".new-2": string(whole)})
	// Somebody else saves a copy just now, so nothing is taken from them.
	saving, err := openIn(t, state, t.TempDir()).writeCopies()
	requireOK(t, err)
	enterAndLeave(t, openIn(t, state, folder))
	if left() != 2 {
		t.Errorf("taken from one that saves: %d left", left())
	}
	saving()
	p = openIn(t, state, folder)
	in, err := p.Enter()
	requireOK(t, err)
	defer in.Leave()
	if left() != 0 {
		t.Errorf("%d left after the start", left())
	}
	if did := clean(t, p); did.Copies != 1 || len(did.Left) != 0 {
		t.Errorf("the rest: %+v", did)
	}
	if found := holding(t, state, rareWord); len(found) != 0 {
		t.Errorf("still in %q", found)
	}
	for _, c := range copies {
		requireOK(t, p.CheckCopy(c.ID))
		if now := copyNow(t, p, c.ID); now.Taken != 1 {
			t.Errorf("%+v", now)
		}
	}
}

// What cannot be cleaned is named and stays as it is, and the others are cleaned.
func TestCopiesThatCannotBeCleaned(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	putNote(t, p, "a", rareWord)
	requireOK(t, p.Put(Record{Kind: "turn", Key: "one", Bytes: bytes.Repeat([]byte("said "), 999)}))
	good, garbage, spoiled, newer, linked, away := saveCopy(t, p), saveCopy(t, p), saveCopy(t, p), saveCopy(t, p), saveCopy(t, p), saveCopy(t, p)
	elsewhere := t.TempDir()
	change := func(c Copy, with func([]byte) []byte) {
		t.Helper()
		data, err := os.ReadFile(copyFile(state, c))
		requireOK(t, err)
		requireOK(t, os.WriteFile(copyFile(state, c), with(data), 0o600))
	}
	change(garbage, func([]byte) []byte { return []byte("no copy") })
	change(spoiled, func(data []byte) []byte { // another record in it is damaged
		return repack(t, data, func(name, text string) (string, string) {
			return name, strings.Replace(text, "said said", "said sage", 1)
		})
	})
	change(newer, func(data []byte) []byte {
		return repack(t, data, func(name, text string) (string, string) {
			return name, strings.Replace(text, `{"form":1,`, `{"form":99,`, 1)
		})
	})
	for _, c := range []Copy{linked, away} {
		to := filepath.Join(elsewhere, c.ID)
		requireOK(t, os.Rename(copyFile(state, c), to))
		requireOK(t, os.Symlink(to, copyFile(state, c)))
	}
	requireOK(t, os.Remove(filepath.Join(elsewhere, away.ID)))
	// A project that is kept here too has the same note and still knows it.
	other := openIn(t, state, t.TempDir())
	_, err := other.RestoreCopy(good.ID)
	requireOK(t, err)
	theirs := saveCopy(t, other)
	// One was carried here from a computer whose project is not kept here.
	far := openIn(t, t.TempDir(), t.TempDir())
	putNote(t, far, "a", rareWord)
	in, err := far.OpenCopy(saveCopy(t, far).ID)
	requireOK(t, err)
	defer in.Close()
	carried, err := p.TakeCopy(in)
	requireOK(t, err)

	forget(t, p, "a")
	did := clean(t, p)
	if did.Copies != 2 {
		t.Errorf("%d were cleaned", did.Copies)
	}
	left := map[string]LeftCopy{}
	for _, l := range did.Left {
		left[l.ID] = l
	}
	for _, c := range []struct {
		name string
		Copy
		holds, named bool
	}{{"garbage", garbage, false, false}, {"spoiled", spoiled, true, true}, {"newer", newer, true, true},
		{"linked", linked, true, true}, {"away", away, false, false}, {"of the other project", theirs, true, true}} {
		l, ok := left[c.ID]
		if !ok || l.Holds != c.holds || l.Why == "" || l.Made.Unix() != c.Made.Unix() || c.named && l.Name != c.Name {
			t.Errorf("%s: %+v", c.name, l)
		}
	}
	if !strings.Contains(left[linked.ID].Why, "link") {
		t.Errorf("why the link stays: %q", left[linked.ID].Why)
	}
	if len(did.Left) != 6 {
		t.Errorf("%d are left: %+v", len(did.Left), did.Left)
	}
	for _, c := range []Copy{good, carried} {
		requireOK(t, p.CheckCopy(c.ID))
		if copyNow(t, p, c.ID).Taken != 1 {
			t.Errorf("%s was not cleaned", c.ID)
		}
	}
	if err := p.CheckCopy(theirs.ID); err != nil || copyNow(t, p, theirs.ID).Taken != 0 {
		t.Error("the copy of the other project was changed", err)
	}
	if data, _ := os.ReadFile(copyFile(state, garbage)); string(data) != "no copy" {
		t.Error("a copy that cannot be read was changed")
	}
	if _, there, err := p.Get("note", "a"); there || err != nil {
		t.Error("the note itself", there, err)
	}
}

// On a disk that takes nothing the copies stay whole and are named. When it takes
// something again, the same call does it.
func TestCopiesOnAReadOnlyDisk(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	putNote(t, p, "a", rareWord)
	c := saveCopy(t, p)
	dir := filepath.Join(state, "copies")
	requireOK(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	forget(t, p, "a")
	if did := clean(t, p); did.Copies != 0 || len(did.Left) != 1 || did.Left[0].ID != c.ID || !did.Left[0].Holds || did.Left[0].Name != p.Name {
		t.Errorf("%+v", did)
	}
	requireOK(t, p.CheckCopy(c.ID))
	requireOK(t, os.Chmod(dir, 0o700))
	if did := clean(t, p); did.Copies != 1 || len(did.Left) != 0 {
		t.Errorf("%+v", did)
	}

	// All copies are away: that is said, and not taken for "there are none".
	requireOK(t, os.Rename(dir, dir+"-away"))
	if did, err := p.CleanCopies(context.Background(), goneNotes...); err != nil || len(did.Left) != 0 {
		t.Errorf("without any copies: %+v, %v", did, err)
	}
	requireOK(t, os.Symlink(filepath.Join(state, "no such disk"), dir))
	if _, err := p.CleanCopies(context.Background(), goneNotes...); err == nil {
		t.Error("nothing was said about copies that are away")
	}
}

// Copies that are saved and removed while something is forgotten: none keeps the words,
// and none that was removed is there again.
func TestCleaningBesideSavingAndRemoving(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	for range 30 {
		requireOK(t, p.Put(Record{Kind: "turn", Key: rand.Text(), Bytes: []byte("said")}))
	}
	for round := range 8 {
		key := fmt.Sprint(round)
		putNote(t, p, key, rareWord)
		var others sync.WaitGroup
		removed := make([]string, 4)
		old := []Copy{saveCopy(t, p), saveCopy(t, p)}
		for n := range 2 {
			others.Go(func() {
				c, err := p.SaveCopy()
				if err != nil {
					t.Error(err)
				}
				time.Sleep(time.Duration(round) * time.Millisecond)
				removed[n], removed[2+n] = c.ID, old[n].ID
				if err := errors.Join(p.RemoveCopy(c.ID), p.RemoveCopy(old[n].ID)); err != nil {
					t.Error(err)
				}
			})
			others.Go(func() {
				if _, err := p.SaveCopy(); err != nil {
					t.Error(err)
				}
			})
		}
		forget(t, p, key)
		clean(t, p)
		others.Wait()
		if found := holding(t, state, rareWord); len(found) != 0 {
			t.Fatalf("round %d: %q", round, found)
		}
		for _, id := range removed {
			if _, err := os.Stat(copyFile(state, Copy{ID: id})); err == nil {
				t.Errorf("round %d: %s is there again", round, id)
			}
		}
	}
}

// A save that began before the Forget can have read the note already. So the cleaning
// waits for its end, and takes the note out of that copy too.
func TestCleaningWaitsForASaveThatRuns(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	putNote(t, p, "a", rareWord)
	c := saveCopy(t, p)
	saving, err := p.writeCopies()
	requireOK(t, err)
	half := filepath.Join(state, "copies", ".new-1") // it has all in it and no name yet
	requireOK(t, os.Rename(copyFile(state, c), half))

	forget(t, p, "a")
	ended := make(chan Cleaned)
	go func() {
		did, err := p.CleanCopies(context.Background(), goneNotes...)
		if err != nil {
			t.Error(err)
		}
		ended <- did
	}()
	select {
	case did := <-ended:
		t.Fatalf("it did not wait: %+v", did)
	case <-time.After(200 * time.Millisecond):
	}
	requireOK(t, os.Rename(half, copyFile(state, c)))
	saving()
	if did := <-ended; did.Copies != 1 || len(holding(t, state, rareWord)) != 0 {
		t.Errorf("%+v, still in %q", did, holding(t, state, rareWord))
	}
}

// A copy that could not be cleaned can still come back. What became part of a forgotten
// note does not come with it.
func TestRestoreLeavesOutWhatBecamePartOfIt(t *testing.T) {
	state := t.TempDir()
	p := openIn(t, state, t.TempDir())
	putNote(t, p, "a", "old")
	putNote(t, p, "taken", "a "+rareWord)
	putNote(t, p, "other", "b KESTREL")
	c := saveCopy(t, p)
	requireOK(t, p.Delete("note", "taken"))
	forget(t, p, "a")
	_, err := p.RestoreCopy(c.ID, Stay{Kind: "gone", Removes: "note", Within: func(record []byte) string {
		of, _, _ := strings.Cut(string(record), " ")
		return of
	}})
	requireOK(t, err)
	notes, err := p.List("note")
	requireOK(t, err)
	if len(notes) != 1 || notes[0].Key != "other" {
		t.Errorf("brought back: %+v", notes)
	}
}
