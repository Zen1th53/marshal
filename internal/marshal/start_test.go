package marshal

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A start clears the temporary folders of a Marshal that does not live any more, and leaves
// those of a living one and everything that is not Marshal's.
func TestStartClearsWhatAKilledMarshalLeft(t *testing.T) {
	in, err := os.MkdirTemp("", "c")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", in)
	// folder is one as Marshal makes it: its lock goes with the process, its socket stays.
	folder := func(name string, more ...string) string {
		path := filepath.Join(in, name)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, file := range append(more, "alive") {
			if err := os.WriteFile(filepath.Join(path, file), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		door, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(path, "work"), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		door.SetUnlinkOnClose(false)
		door.Close()
		return path
	}
	killed, lives, foreign := folder("marshal-1"), folder("marshal-2"), folder("marshal-3", "notes.txt")
	lock, err := os.Open(filepath.Join(lives, "alive"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	r, p := playedHere(t, filepath.Join(t.TempDir(), "walk.play"))
	defer r.close()
	p.until("the page", func(f frame) bool { return f.Conversation.ID != "" })
	for path, stays := range map[string]bool{killed: false, lives: true, foreign: true} {
		if _, err := os.Stat(path); os.IsNotExist(err) == stays {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// A page that was open before a restart opens again with its button: Marshal is at
// the same address, knows the browser's key and gives it a link that works.
func TestPageOpensAgain(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, _ := begin(t, folder, state)
	old := visit(t, r)
	r.close()
	r, _ = begin(t, folder, state)
	defer r.close()
	key, _ := old.key.(string)
	link := (&page{t: t, base: old.base, bearer: key}).post("/api/again", nil).Link
	visitLink(t, old.base+link).until("the engines in the page that was opened again", func(f frame) bool { return f.Conversation.Facts.Model.Current == "opus" })
}

// Any folder of the computer is found by presses, also one that Marshal never had open.
func TestFolderIsFoundByPresses(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	above := os.Getenv("HOME")
	for _, name := range []string{"garden", ".hidden"} {
		if err := os.Mkdir(filepath.Join(above, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := startPage(t, r)
	got := p.get("/api/places/install?what=inside") // begins at home
	if !strings.Contains(got, `"garden"`) || strings.Contains(got, ".hidden") {
		t.Fatalf("not what is in the folder: %s", got)
	}
	got = p.get("/api/places/install?what=inside&folder=" + url.QueryEscape(filepath.Join(above, "garden")))
	if !strings.Contains(got, `"done"`) || !strings.Contains(got, filepath.Base(above)) {
		t.Fatalf("not the folder with the way back: %s", got)
	}
}

// A second start in the same folder is refused with one sentence and a fresh link to the page
// of the Marshal that runs. It changes nothing there, and once that one is closed it opens.
func TestSecondStartIsRefused(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, _ := begin(t, folder, state)
	p, f := startPage(t, r)
	p.say(f, "Keep this")
	p.until("the reply", complete)
	second, err := open(newHeads(), folder, state, 0)
	there := (*openedElsewhere)(nil)
	if second != nil || !errors.As(err, &there) {
		t.Fatalf("not refused: %v", err)
	}
	if got := err.Error(); got != "Marshal is already open in this folder, in another window or terminal." {
		t.Errorf("it says %q", got)
	}
	if !strings.HasPrefix(there.link, p.base+"/?t=") {
		t.Fatalf("no link to %s: %q", p.base, there.link)
	}
	visitLink(t, there.link).until("the page of the first one", func(f frame) bool { return f.Top.Project == filepath.Base(folder) })
	r.close()
	r, _ = begin(t, folder, state)
	defer r.close()
	if all, err := r.conversations(); err != nil || len(all) != 1 {
		t.Fatalf("what was there is not whole: %+v %v", all, err)
	}
}
