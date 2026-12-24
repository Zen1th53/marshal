//go:build external && (linux || darwin)

package process

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A tool in a session of its own, whose father is gone, ends with the program.
func TestStopEndsEverything(t *testing.T) {
	p, err := Start(Order{Program: "/bin/sh", Args: []string{"-c", `set -m; (sleep 300 & echo $!; sleep 2) & sleep 300 & echo $!; cat; exec sleep 300`},
		Folder: t.TempDir(), Env: []string{"PATH=" + os.Getenv("PATH")}})
	if err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(p.Output())
	var tools []int
	for len(tools) < 2 && lines.Scan() {
		pid, err := strconv.Atoi(strings.TrimSpace(lines.Text()))
		if err != nil {
			t.Fatal(err)
		}
		tools = append(tools, pid)
	}
	time.Sleep(3 * time.Second) // the father of the first one ends
	if err := p.Stop(); err != nil {
		t.Error(err)
	}
	for _, pid := range tools {
		if _, alive, _ := identify(pid); alive {
			t.Errorf("process %d still runs", pid)
		}
	}
}

// What a Marshal that is gone left behind is ended, and what another one runs is not.
func TestEndLeft(t *testing.T) {
	book := t.TempDir()
	start := func() *Process {
		p, err := Start(Order{Program: "/bin/sh", Args: []string{"-c", "sleep 300"}, Folder: t.TempDir(), Env: []string{"PATH=" + os.Getenv("PATH")}, Book: book})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Stop() })
		return p
	}
	start()
	if ended := EndLeft(book); ended != 0 {
		t.Errorf("%d of a living Marshal were ended", ended)
	}
	orphan := start()
	if _, err := orphan.look(); err != nil {
		t.Fatal(err)
	}
	mine := bookIn(book)
	mine.Owner.Start = "another time" // as if the Marshal that wrote it had ended
	other := t.TempDir()
	mine.Folder = other
	mine.Open(orphan.family.live[0].id.mark())
	if ended := EndLeft(other); ended == 0 {
		t.Error("nothing was ended")
	}
}
