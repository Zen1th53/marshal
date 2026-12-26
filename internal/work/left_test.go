package work

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
