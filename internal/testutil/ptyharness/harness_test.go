//go:build linux || darwin

package ptyharness

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const programEnv = "PTYHARNESS_TEST_PROGRAM"

// TestMain lets the test binary stand in for the programs it runs.
func TestMain(m *testing.M) {
	switch os.Getenv(programEnv) {
	case "":
		os.Exit(m.Run())
	case "fullscreen":
		os.Exit(fullScreen())
	case "deaf":
		signal.Ignore(syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
		child := exec.Command("sleep", "300") // inherits the ignored signals
		if err := child.Start(); err != nil {
			os.Exit(1)
		}
		fmt.Printf("child %d.", child.Process.Pid)
		time.Sleep(5 * time.Minute)
	case "leaves tools":
		signal.Ignore(syscall.SIGTERM, syscall.SIGHUP)
		same, own := exec.Command("sleep", "300"), exec.Command("sleep", "300") // both ignore them too
		own.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if same.Start() != nil || own.Start() != nil {
			os.Exit(1)
		}
		asked := make(chan os.Signal, 1)
		signal.Notify(asked, syscall.SIGTERM)
		fmt.Printf("%d %d.", same.Process.Pid, own.Process.Pid)
		<-asked
		os.Exit(3)
	case "flood":
		for range 20000 {
			fmt.Println("0123456789012345678901234567890123456789")
		}
		fmt.Print("flood done")
	case "environment":
		fmt.Printf("tmux=%q term=%q", os.Getenv("TMUX")+os.Getenv("TMUX_PANE"), os.Getenv("TERM"))
	}
}

// fullScreen shows its size and the last key, in colour, on the alternate
// screen. q leaves it with exit code 7.
func fullScreen() int {
	if _, err := term.MakeRaw(0); err != nil {
		return 1
	}
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	keys := make(chan string)
	go func() {
		buf := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				return
			}
			keys <- string(buf[:n])
		}
	}()
	size := func() {
		cols, rows, _ := term.GetSize(0)
		fmt.Printf("\x1b[2;1H\x1b[Ksize %dx%d", cols, rows)
	}
	fmt.Print("shell\x1b[?1049h\x1b[2J\x1b[H\x1b[1;38;5;208;48;2;1;2;3mred\x1b[0m žś漢")
	size()
	for {
		select {
		case <-resized:
			size()
		case key := <-keys:
			if key == "q" {
				fmt.Print("\x1b[?1049l")
				return 7
			}
			fmt.Printf("\x1b[3;1H\x1b[Kkey %q", key)
		}
	}
}

func startProgram(t *testing.T, name string, opts Options) *Terminal {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if opts.Env == nil {
		opts.Env = os.Environ()
	}
	opts.Env = append(opts.Env, programEnv+"="+name)
	return Start(t, opts, exe)
}

func TestFullScreenProgram(t *testing.T) {
	p := startProgram(t, "fullscreen", Options{Cols: 80, Rows: 24})
	p.WaitText("size 80x24")
	if got := p.Row(0); got != "red žś漢" {
		t.Fatalf("first row %q", got)
	}
	want := Cell{Text: "r", Foreground: "208", Background: "1;2;3", Bold: true}
	if got := p.Cell(0, 0); got != want {
		t.Fatalf("coloured cell %+v, want %+v", got, want)
	}
	if got := p.Cell(4, 0); got != (Cell{Text: "ž"}) {
		t.Fatalf("plain cell %+v", got)
	}
	for _, key := range []string{"a", Enter, Up, F11, Ctrl('c')} {
		p.Type(key)
		p.WaitText("key " + strconv.Quote(key))
	}
	p.Resize(100, 30)
	p.WaitText("size 100x30")
	if got := strings.Count(p.Text(), "\n"); got != 29 {
		t.Fatalf("%d line breaks on a 30-row screen", got)
	}
	p.Type("q")
	if code := p.Exit(); code != 7 {
		t.Fatalf("exit code %d, want 7", code)
	}
	// The main screen is back, with what was on it.
	if got := p.Row(0); got != "shell" {
		t.Fatalf("first row after leaving %q", got)
	}
	if err := p.Stop(); err != nil {
		t.Fatalf("stop after the end: %v", err)
	}
}

func TestHungProgramIsStoppedByIdentity(t *testing.T) {
	p := startProgram(t, "deaf", Options{Grace: 200 * time.Millisecond})
	line := p.WaitFor("the child's PID", func(s string) bool { return strings.Contains(s, ".") })
	id := p.Identity()
	if now, err := startOf(id.PID); err != nil || now == "" || now != id.Start {
		t.Fatalf("identity %+v, the kernel says %q, %v", id, now, err)
	}
	child, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "child "), "."))
	if err != nil {
		t.Fatal(err)
	}

	// The same PID with another start value is another process.
	if err := signalGroup(Identity{PID: id.PID, Start: id.Start + "0"}, syscall.SIGKILL); err == nil {
		t.Fatal("a process with another start value was signalled")
	}
	time.Sleep(50 * time.Millisecond)
	if now, _ := startOf(id.PID); now != id.Start {
		t.Fatal("the refused signal reached the process")
	}

	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{id.PID, child} {
		waitGone(t, pid)
	}
	if status := p.state.Sys().(syscall.WaitStatus); status.Signal() != syscall.SIGKILL {
		t.Fatalf("ended by %v; it ignores everything but SIGKILL", status.Signal())
	}
	if err := signalGroup(id, syscall.SIGKILL); err != nil {
		t.Fatalf("signalling a process that is gone: %v", err)
	}
}

// The program ends when it is asked. Its tools do not: one ignores the request,
// the other has a session of its own.
func TestStopAlsoEndsToolsThatOutliveTheProgram(t *testing.T) {
	p := startProgram(t, "leaves tools", Options{Grace: 5 * time.Second})
	line := p.WaitFor("the tools' PIDs", func(s string) bool { return strings.Contains(s, ".") })
	var same, own int
	if _, err := fmt.Sscanf(line, "%d %d.", &same, &own); err != nil {
		t.Fatal(err)
	}
	if group, err := syscall.Getpgid(own); err != nil || group != own {
		t.Fatalf("the second tool is in group %d, %v", group, err)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	if code := p.Exit(); code != 3 {
		t.Errorf("the program ended with %d, want the 3 of a program that was asked", code)
	}
	for _, pid := range []int{p.Identity().PID, same, own} {
		waitGone(t, pid)
	}
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		start, err := startOf(pid)
		if err == nil && start == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d still runs (%q, %v)", pid, start, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOutputIsReadToTheEnd(t *testing.T) {
	p := startProgram(t, "flood", Options{Rows: 5})
	if code := p.Exit(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if got := p.Row(4); got != "flood done" {
		t.Fatalf("last row %q", got)
	}
}

func TestSurroundingMultiplexerIsHidden(t *testing.T) {
	p := startProgram(t, "environment", Options{Env: append(os.Environ(), "TMUX=/tmp/x,1,0", "TMUX_PANE=%1", "TERM=screen")})
	p.Exit()
	if got := p.Row(0); got != `tmux="" term="xterm-256color"` {
		t.Fatalf("the program saw %s", got)
	}
}

func TestStartReportsAMissingProgram(t *testing.T) {
	before := openDescriptors(t)
	for range 3 {
		if _, err := start(t, Options{Cols: 80, Rows: 24}, "/nonexistent/program", nil); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("error %v", err)
		}
	}
	if after := openDescriptors(t); after > before {
		t.Fatalf("%d descriptors open, %d before", after, before)
	}
}

func openDescriptors(t *testing.T) int {
	t.Helper()
	open := 0
	for fd := range 256 {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
			open++
		}
	}
	return open
}
