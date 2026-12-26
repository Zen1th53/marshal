//go:build external && unix

package marshal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
)

// Other processes at the memory of one project. Each is this test binary, which runs only
// the test that started it, in folders of the test.

func anotherProcess(t *testing.T, role string, env ...string) *exec.Cmd {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(append(os.Environ(), env...), "MARSHAL_TEST_ROLE="+role)
	return cmd
}

// A Marshal that is killed in the middle of its saves loses nothing that it has confirmed on
// the page, and the next start finds each memory whole: as it was before the last click or as
// that click made it. While it lives, no second one starts in its project.
func TestKilledWhileItSaves(t *testing.T) {
	folder, state := os.Getenv("MARSHAL_TEST_FOLDER"), os.Getenv(stateVariable)
	if os.Getenv("MARSHAL_TEST_ROLE") == "writer" {
		m := remembers(t, folder, state)
		from, _ := strconv.Atoi(os.Getenv("MARSHAL_TEST_FROM"))
		for n := from; ; n++ {
			if n%3 == 0 {
				title := fmt.Sprint("Note ", n)
				if err := m.r.needsOfTerminal(nil).Memory.Add(title, "Body of "+title, "fact"); err != nil {
					t.Fatal(err)
				}
			}
			c := m.one("Count")
			m.press("edit", map[string]any{"id": c.ID, "title": "Count", "body": fmt.Sprint(n), "kind": "fact", "seen": c.Changed})
			fmt.Println("saved", n)
		}
	}
	folder, state = t.TempDir(), t.TempDir()
	m := remembers(t, folder, state)
	if err := m.r.needsOfTerminal(nil).Memory.Add("Count", "0", "fact"); err != nil {
		t.Fatal(err)
	}
	last, inside := 0, 0
	for round := range 24 {
		m.r.close()
		cmd := anotherProcess(t, "writer", "MARSHAL_TEST_FOLDER="+folder, stateVariable+"="+state, fmt.Sprint("MARSHAL_TEST_FROM=", last+1))
		said := &lockedText{first: make(chan struct{})}
		cmd.Stdout, cmd.Stderr = said, said
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-said.first:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("it never saved: %s", said)
		}
		if round == 0 {
			h := newHeads()
			h.engines = &duo{playedEngine: &playedEngine{Head: engines.New()}}
			if _, err := open(h, folder, state, 0); err == nil || !strings.Contains(err.Error(), "Marshal is already open in this folder") {
				t.Errorf("a second one started: %v", err)
			}
		}
		time.Sleep(time.Duration(round*7) * time.Millisecond)
		if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
			t.Fatalf("it ended by itself: %v %s", err, said)
		}
		var exit *exec.ExitError
		if err := cmd.Wait(); !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatalf("not killed: %v %s", err, said)
		}
		saved := last
		for _, line := range strings.Split(said.String(), "\n") {
			if number, ok := strings.CutPrefix(line, "saved "); ok {
				saved, _ = strconv.Atoi(number)
			}
		}
		m.open()
		now, err := strconv.Atoi(m.one("Count").Body)
		if err != nil || now != saved && now != saved+1 {
			t.Fatalf("round %d: %d was confirmed, and now it is %d: %v", round, saved, now, err)
		}
		if now == saved+1 {
			inside++
		}
		glass := m.r.needsOfTerminal(nil).Memory
		all, err := glass.Search("")
		notes := map[string]string{}
		for _, one := range all {
			notes[one.Title] = one.Body
		}
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for n := 3; n <= saved; n += 3 {
			if title := fmt.Sprint("Note ", n); notes[title] != "Body of "+title {
				t.Fatalf("round %d: %q is lost or damaged: %q", round, title, notes[title])
			}
		}
		// What was begun after the last confirmed click may wait or be kept, and is whole.
		waiting, err := glass.Waiting()
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for _, one := range waiting {
			if one.Body != "Body of "+one.Title {
				t.Fatalf("round %d: half a proposal: %+v", round, one)
			}
			if err := glass.ChooseSeen(one.ID, "keep", one.Changed, "", time.Time{}); err != nil {
				t.Fatal(err)
			}
		}
		last = now
	}
	t.Logf("24 hard ends in %d confirmed saves; %d times the save after them was whole too", last, inside)
}

// Tool servers of two engines, each a process, propose while both windows change and keep
// memories. Nothing is lost and nothing is written over.
func TestProcessesShareTheMemory(t *testing.T) {
	const each = 20
	folder, state := os.Getenv("MARSHAL_TEST_FOLDER"), os.Getenv(stateVariable)
	if role := os.Getenv("MARSHAL_TEST_ROLE"); role != "" {
		var calls strings.Builder
		for n := range each {
			fmt.Fprintf(&calls, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"memory_remember","arguments":{"title":"%s %d","body":"By %s.","kind":"fact"}}}`+"\n", n+1, role, n, role)
		}
		var told bytes.Buffer
		if _, err := serveTools(strings.Split(os.Getenv("MARSHAL_TEST_ARGS"), "\n"), strings.NewReader(calls.String()), &told); err != nil || strings.Contains(told.String(), `"isError":true`) {
			t.Fatalf("%v %s", err, told.String())
		}
		return
	}
	folder, state = t.TempDir(), t.TempDir()
	m := remembers(t, folder, state)
	if err := m.r.needsOfTerminal(nil).Memory.Add("Count", "0", "fact"); err != nil {
		t.Fatal(err)
	}
	start, err := m.r.memory.ToolsStart(folder, "c1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, end := context.WithTimeout(t.Context(), 60*time.Second)
	defer end()
	var both sync.WaitGroup
	for _, name := range []string{"Claude", "Codex"} {
		cmd := anotherProcess(t, name, "MARSHAL_TEST_FOLDER="+folder, stateVariable+"="+state, "MARSHAL_TEST_ARGS="+strings.Join(start.Args, "\n"))
		both.Go(func() {
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: %v %s", name, err, out)
			}
		})
	}
	over := make(chan struct{})
	go func() { both.Wait(); close(over) }()
	edits, kept := 0, 0
	for running := true; running || kept < 2*each; {
		select {
		case <-over:
			running = false
		case <-ctx.Done():
			t.Fatalf("%d kept after %d changes", kept, edits)
		default:
		}
		c := m.one("Count")
		edits++
		m.press("edit", map[string]any{"id": c.ID, "title": "Count", "body": fmt.Sprint(edits), "kind": "fact", "seen": c.Changed})
		glass := m.r.needsOfTerminal(nil).Memory
		waiting, err := glass.Waiting()
		if err != nil {
			t.Fatal(err)
		}
		if len(waiting) > 0 {
			one := waiting[0]
			if err := glass.ChooseSeen(one.ID, "keep", one.Changed, "", time.Time{}); err != nil {
				t.Fatal(err)
			}
			kept++
		}
	}
	m.r.close()
	m.open()
	all, err := m.r.needsOfTerminal(nil).Memory.Search("")
	names := map[string]bool{}
	for _, one := range all {
		names[one.Title] = true
	}
	if err != nil || len(all) != 2*each+1 || len(names) != len(all) || m.one("Count").Body != fmt.Sprint(edits) {
		t.Fatalf("%d memories after %d changes, the count is %s: %v", len(all), edits, m.one("Count").Body, err)
	}
	t.Logf("%d proposals of two processes and %d changes of the page, none lost", 2*each, edits)
}

// lockedText is what a process has said so far.
type lockedText struct {
	mu    sync.Mutex
	text  bytes.Buffer
	once  sync.Once
	first chan struct{} // closed with the first line about a save
}

func (l *lockedText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, err := l.text.Write(p)
	if strings.Contains(l.text.String(), "saved ") {
		l.once.Do(func() { close(l.first) })
	}
	return n, err
}

func (l *lockedText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}
