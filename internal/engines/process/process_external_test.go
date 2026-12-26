//go:build external && (linux || darwin)

package process

import (
	"bufio"
	"os"
	"os/exec"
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

const crashBook = "MARSHAL_TEST_CRASH_BOOK"

// A Marshal that is killed cannot end anything. The next one ends the program and also the
// tool in a group of its own, which do not notice that their input is closed.
func TestEndLeftAfterCrash(t *testing.T) {
	if book := os.Getenv(crashBook); book != "" { // this is the Marshal that will be killed
		p, err := Start(Order{Program: "/bin/sh", Args: []string{"-c", `set -m; sleep 300 & echo $! $$; exec sleep 300`},
			Folder: t.TempDir(), Env: []string{"PATH=" + os.Getenv("PATH")}, Book: book})
		if err != nil {
			t.Fatal(err)
		}
		line, _ := bufio.NewReader(p.Output()).ReadString('\n')
		time.Sleep(lookEvery + lookEvery/2) // until the tool is written down
		_, _ = os.Stdout.WriteString("runs " + line)
		time.Sleep(time.Minute)
		return
	}
	book := t.TempDir()
	marshal := exec.Command(os.Args[0], "-test.run=^TestEndLeftAfterCrash$")
	marshal.Env = append(os.Environ(), crashBook+"="+book)
	out, err := marshal.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := marshal.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	kill := func() {
		if !killed {
			killed = true
			_ = marshal.Process.Kill()
			_ = marshal.Wait()
		}
	}
	t.Cleanup(func() { kill(); EndLeft(book) })
	var left []identity
	for lines := bufio.NewScanner(out); left == nil && lines.Scan(); {
		if numbers, ok := strings.CutPrefix(lines.Text(), "runs "); ok {
			for _, number := range strings.Fields(numbers) {
				pid, _ := strconv.Atoi(number)
				id, alive, err := identify(pid)
				if err != nil || !alive {
					t.Fatalf("process %d does not run: %v", pid, err)
				}
				left = append(left, id)
			}
		}
	}
	if len(left) != 2 {
		t.Fatalf("%d programs were started", len(left))
	}
	if ended := EndLeft(book); ended != 0 {
		t.Fatalf("%d were ended while their Marshal runs", ended)
	}
	kill()
	for _, id := range left {
		if now, alive, _ := identify(id.pid); !alive || now != id {
			t.Fatalf("process %d ended with its Marshal, so this shows nothing", id.pid)
		}
	}
	if ended := EndLeft(book); ended != 2 {
		t.Errorf("%d were ended", ended)
	}
	for _, id := range left {
		if now, alive, _ := identify(id.pid); alive && now == id {
			t.Errorf("process %d still runs", id.pid)
		}
	}
	if files, _ := os.ReadDir(book); len(files) != 0 {
		t.Errorf("%d pages are left", len(files))
	}
}
