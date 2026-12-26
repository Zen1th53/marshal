package marshal

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
)

// Marshal that starts itself anew, and its saved copies, seen from the Web page, with only
// the engines played.

// living runs the program until the end of the test. Each start of it comes out of starts.
func living(t *testing.T, folder, state string) (starts <-chan *root) {
	t.Helper()
	alone(t)
	t.Chdir(folder)
	shown, over := make(chan *root, 9), make(chan error, 1)
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		over <- program{state: state, heads: func() *heads {
			h := newHeads()
			h.engines = &playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}
			return h
		}, show: func(ctx context.Context, r *root, _ bool) error {
			shown <- r
			<-ctx.Done()
			return nil
		}}.run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-over:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(20 * time.Second):
			t.Error("it did not end")
		}
	})
	return shown
}

// again is the page after the press on "Open Marshal again".
func (p *page) again() (*page, frame) {
	p.t.Helper()
	key, _ := p.key.(string)
	link := (&page{t: p.t, base: p.base, bearer: key}).post("/api/again", nil).Link
	next := visitLink(p.t, p.base+link)
	return next, next.until("the page that was opened again", func(f frame) bool { return f.Conversation.Facts.Model.Current == "opus" })
}

// A saved copy comes back with one press: what came after it is gone, is itself a copy,
// and the page that was open finds Marshal again.
func TestCopyIsBroughtBack(t *testing.T) {
	starts := living(t, t.TempDir(), t.TempDir())
	r := next(t, starts)
	p, f := startPage(t, r)
	p.say(f, "Before the copy")
	f = p.until("the reply", complete)
	p.do("copies", "save", map[string]any{})
	all, _, err := r.opened.Copies()
	if err != nil || len(all) != 1 {
		t.Fatalf("not one copy: %+v %v", all, err)
	}
	p.conversation(f, "new", "")
	p.say(p.until("an empty conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 }), "After the copy")
	f = p.until("the second reply", complete)

	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "new", "target": "", "request": "another"})
	p.say(p.until("another empty conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 }), "Please ask")
	f = p.until("the question", asks)
	if got := p.ask("/api/do", map[string]any{"section": "copies", "action": "restore", "id": all[0].ID}); got["status"] != "refused" {
		t.Fatalf("brought back under a reply that runs: %v", got)
	}
	if err := r.restoreCopy(all[0].ID); err == nil || !strings.Contains(err.Error(), "still runs") {
		t.Fatalf("the root does not see the reply: %v", err)
	}
	p.decide(f, "Yes", "")
	p.until("the third reply", complete)

	for r.atWork() { // the news of the end comes a moment after the page's
		time.Sleep(time.Millisecond)
	}
	p.do("copies", "restore", map[string]any{"id": all[0].ID})
	r = next(t, starts)
	p, f = p.again()
	p.shows("that it was brought back", func(f frame) bool {
		return strings.Contains(strings.Join(f.Notices, " "), "The saved copy was brought back.")
	})
	if list := p.conversation(f, "sessions", ""); len(list.Sessions) != 1 || list.Sessions[0].Title != "Before the copy" {
		t.Fatalf("not as it was: %+v", list.Sessions)
	}
	if all, _, _ := r.opened.Copies(); len(all) != 2 {
		t.Fatalf("what was there is not kept: %+v", all)
	}

	// The terminal window has the same way.
	if err := r.needsOfTerminal(nil).Copies.Restore(all[0].ID); err != nil {
		t.Fatal(err)
	}
	next(t, starts)
}

// Another project folder opens with one press, in both windows, and a folder that is gone
// leads back to the one before.
func TestAnotherFolderOpens(t *testing.T) {
	first, second, state := t.TempDir(), t.TempDir(), t.TempDir()
	known := project.New()
	known.KeepIn(state)
	other, err := known.Open(second)
	if err != nil {
		t.Fatal(err)
	}
	starts := living(t, first, state)
	r := next(t, starts)
	here := r.opened.Folder
	p, _ := startPage(t, r)
	if list := p.get("/api/places/install?what=folders"); !strings.Contains(list, other.Folder) {
		t.Fatalf("the folder is not offered: %s", list)
	}
	p.do("install", "folder", map[string]any{"id": other.Folder})
	r = next(t, starts)
	if r.opened.Folder != other.Folder {
		t.Fatalf("not in the other folder: %s", r.opened.Folder)
	}
	if _, f := p.again(); f.Top.Project != filepath.Base(other.Folder) {
		t.Fatalf("the page has the project %q", f.Top.Project)
	}

	open := r.needsOfTerminal(nil).Install.OpenFolder
	if err := open(t.Context(), other.Folder); err == nil {
		t.Fatal("opened where it is already")
	}
	if err := open(t.Context(), here); err != nil {
		t.Fatal(err)
	}
	if r = next(t, starts); r.opened.Folder != here {
		t.Fatalf("not back: %s", r.opened.Folder)
	}

	// It goes away between the press and the start.
	if err := r.startAgain(after{folder: filepath.Join(second, "gone")}); err != nil {
		t.Fatal(err)
	}
	r = next(t, starts)
	told := r.before.said()
	if r.opened.Folder != here || !strings.Contains(told, "could not open the folder") {
		t.Fatalf("not back with a word about it: %s %q", r.opened.Folder, told)
	}
}

// A press in Settings that cannot be read stops no conversation: one line says so.
func TestUnreadableChoiceIsTold(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, _ := begin(t, folder, state)
	defer r.close()
	p, f := startPage(t, r)
	if err := r.opened.Put(project.Record{Kind: settingKind, Key: "accounts", Bytes: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	damage(t, state, "accounts")
	p.say(f, "Begin")
	p.until("the reply and the line", func(f frame) bool {
		return ended(1)(f) && rawHas("Marshal could not read in Settings which account you chose")(f)
	})
}

// damage overwrites the kept record with that key.
func damage(t *testing.T, state, key string) {
	t.Helper()
	found := 0
	_ = filepath.WalkDir(state, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if data, _ := os.ReadFile(path); strings.Contains(strings.SplitN(string(data), "\n", 2)[0], `"`+key+`"`) {
			found++
			return os.WriteFile(path, []byte("damaged"), 0o600)
		}
		return nil
	})
	if found != 1 {
		t.Fatalf("%d records %q", found, key)
	}
}

// A copy of the project's records is made with one press, stands in the list, can be
// checked, taken away as a file, brought in again and removed.
func TestSavedCopies(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Keep this")
	p.until("the reply", complete)
	p.do("copies", "save", map[string]any{})
	all, unreadable, err := r.needsOfWeb().Copies.List()
	if err != nil || unreadable != 0 || len(all) != 1 || !all[0].Same || all[0].Size == 0 {
		t.Fatalf("not one copy: %+v %d %v", all, unreadable, err)
	}
	p.until("the copy on the page, with a way to bring it back", rawHas(all[0].ID, `"restore":true`))
	p.do("copies", "check", map[string]any{"id": all[0].ID})
	file := p.get("/api/places/copies?what=file&id=" + url.QueryEscape(all[0].ID))
	if int64(len(file)) != all[0].Size {
		t.Fatalf("not the whole file: %d of %d bytes", len(file), all[0].Size)
	}
	p.do("copies", "remove", map[string]any{"id": all[0].ID})
	if err := r.needsOfWeb().Copies.Take(strings.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	if again, _, _ := r.needsOfWeb().Copies.List(); len(again) != 1 || !again[0].Same {
		t.Fatalf("not taken in: %+v", again)
	}
}
