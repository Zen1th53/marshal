package work

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The tests make their temporary folders in one of their own. Its path is short, because
// that of a socket has to be.
func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("/tmp", "mw-")
	if err != nil {
		panic(err)
	}
	os.Setenv("TMPDIR", folder)
	code := m.Run()
	os.RemoveAll(folder)
	os.Exit(code)
}

// What a killed Marshal has left goes at the next start, and nothing else.
func TestClearLeft(t *testing.T) {
	in, err := os.MkdirTemp("", "c")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", in)
	old := time.Now().Add(-48 * time.Hour)
	// socket makes a place where nobody listens any more, or somebody does.
	socket := func(name string, lives bool) string {
		folder := filepath.Join(in, name)
		os.Mkdir(folder, 0o700)
		door, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(folder, "work"), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		if lives {
			t.Cleanup(func() { door.Close() })
		} else {
			door.SetUnlinkOnClose(false)
			door.Close()
		}
		return folder
	}
	with := func(name, file string) string {
		folder := filepath.Join(in, name)
		os.Mkdir(folder, 0o700)
		put(t, folder, file, "")
		return folder
	}
	age := func(folder string) string { os.Chtimes(folder, old, old); return folder }

	killed := socket("marshal-1", false)
	put(t, killed, "alive", "") // its lock went with the process
	goes := []string{killed, with("marshal-2", "alive"), age(socket("marshal-3", false)), age(with("marshal-4", "index"))}
	foreign := age(socket("marshal-5", false))
	put(t, foreign, "notes.txt", "mine")
	age(foreign)
	stays := []string{foreign, age(socket("marshal-6", true)), socket("marshal-7", false), with("marshal-8", "index"),
		age(with("marshal-9", "work")), age(socket("marshal-door-1", false)), age(with("marshal-operator-501", "index"))}
	w := newTalks(t)
	tools, err := w.ToolsFor("marshal", "one")
	if err != nil {
		t.Fatal(err)
	}
	mine := filepath.Dir(tools.Args[1])
	if filepath.Dir(mine) != in {
		t.Fatal(mine)
	}
	stays = append(stays, age(mine))

	New().ClearLeft()
	for _, f := range goes {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s is still there", f)
		}
	}
	for _, f := range stays {
		if _, err := os.Stat(f); err != nil {
			t.Error(err)
		}
	}
	if guest, err := net.Dial("unix", tools.Args[1]); err != nil {
		t.Error(err)
	} else {
		guest.Close()
	}
	w.Close()
	if _, err := os.Stat(mine); !os.IsNotExist(err) {
		t.Error("a normal end leaves its folder")
	}
}

// A file that the user changes is offered as soon as somebody asks, without a job.
func TestOwnChangesAreOfferedAtOnce(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	if err := b.Mark(ctx, "talk"); err != nil {
		t.Fatal(err)
	}
	offered := func(since, folder bool) {
		t.Helper()
		all, err := b.Sources(ctx, Source{Key: "talk"})
		if err != nil || len(all) < 2 || all[0].Empty == since || all[1].Empty == folder {
			t.Errorf("%+v %v", all, err)
		}
	}
	offered(false, false)
	put(t, b.repo, "a.txt", "two\n")
	offered(true, true)
	if err := b.Mark(ctx, "talk"); err != nil {
		t.Fatal(err)
	}
	offered(false, true)
	put(t, b.repo, "a.txt", "ten\n") // the same size, and changed before
	offered(true, true)
	put(t, b.repo, "a.txt", "one\n")
	offered(true, false)
}

// Git writes down the time of a file in whole seconds on some computers. A change in the
// same second as a commit, with the same size, is seen all the same.
func TestChangeInTheSecondOfACommit(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second))) // a whole second is left
	put(t, b.repo, "a.txt", "two\n")
	b.git("add", "-A")
	put(t, b.repo, "a.txt", "ten\n")
	time.Sleep(1100 * time.Millisecond)
	d, err := b.Changes(ctx, Source{Kind: "folder"})
	if err != nil || len(d.Files) != 1 || len(d.Files[0].Lines) == 0 || !strings.Contains(fmt.Sprint(d.Files[0].Lines), "ten") {
		t.Errorf("%+v %v", d, err)
	}
}
