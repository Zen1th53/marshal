//go:build linux

package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/ptyharness"
)

// patientSignIn is a sign-in program that says when it was resumed, waits for
// the file finish, and then for one typed line. With deaf it ignores SIGTERM.
const patientSignIn = `#!/bin/sh
if [ "$2" = status ]; then
  if [ -f "@DIR/in" ]; then echo "Logged in"; exit 0; fi
  echo "Not logged in" >&2; exit 1
fi
[ "$*" = login ] || exit 1
[ ! -f "@DIR/deaf" ] || trap '' TERM
trap 'echo x >> "@DIR/resumed"' CONT
echo "SIGN IN HERE"
while [ ! -f "@DIR/finish" ]; do echo x >> "@DIR/beats"; sleep 0.1; done
echo "CODE PLEASE"
read -r code
[ "$code" = open ] || exit 3
touch "@DIR/in"
`

// patientSignInDir is a folder with the program as codex.
func patientSignInDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "codex"), []byte(strings.ReplaceAll(patientSignIn, "@DIR", dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// startSignInChild runs the test itself in a terminal of its own.
func startSignInChild(t *testing.T, dir string) *ptyharness.Terminal {
	t.Helper()
	return ptyharness.Start(t, ptyharness.Options{Cols: 140, Rows: 40, Timeout: 30 * time.Second,
		Env: append(os.Environ(), "PATIENT_SIGNIN_DIR="+dir, "MARSHAL_WEB_OPEN=0", "CODEX_HOME="+dir)},
		os.Args[0], "-test.run=^"+strings.SplitN(t.Name(), "/", 2)[0]+"$")
}

// signInChildDir is the folder in the child, "" in the test itself.
func signInChildDir(t *testing.T) string {
	dir := os.Getenv("PATIENT_SIGNIN_DIR")
	if dir != "" {
		// Set here: the test program takes the providers off its PATH first.
		t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return dir
}

// signInRuns reports whether a process of the program in dir is alive, also one
// that has a process namespace of its own.
func signInRuns(t *testing.T, dir string) bool {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(files, func(name string) bool {
		line, _ := os.ReadFile(name)
		return strings.Contains(string(line), filepath.Join(dir, "bin", "codex"))
	})
}

func putFile(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Error(err)
	}
}

func fileText(dir, name string) string {
	data, _ := os.ReadFile(filepath.Join(dir, name))
	return string(data)
}

// signInOnce signs in to codex once the Board runs and writes down the answer.
func signInOnce(t *testing.T, w *Workspace, dir string) {
	w.terminal = NewTerminal(os.Stdin, os.Stdout)
	w.uiEvents = make(chan func(), 64)
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		for ctx.Err() == nil && fileText(dir, "go") == "" {
			time.Sleep(20 * time.Millisecond)
		}
		answer, err := w.signInHere(ctx, "codex")
		if err != nil {
			answer = "ERROR " + err.Error()
		}
		putFile(t, dir, "answer", answer)
	})
}

// boardOnScreen reports Marshal's own screen, also with a card that waits.
func boardOnScreen(screen string) bool {
	return (strings.Contains(screen, "MARSHAL") || strings.Contains(screen, "waits on you")) && !strings.Contains(screen, "own program")
}

// leaveBoard presses Ctrl+C twice.
func leaveBoard(t *testing.T, term *ptyharness.Terminal) {
	t.Helper()
	term.Type(ptyharness.Ctrl('c'))
	term.WaitText("Press Ctrl+C again")
	term.Type(ptyharness.Ctrl('c'))
	if code := term.Exit(); code != 0 {
		t.Fatalf("exit code %d\n%s", code, term.Text())
	}
}

// Ctrl+Z in the sign-in program does not leave the owner with a stopped program
// and a dead terminal: it is resumed, and the sign-in ends as always.
func TestCtrlZInTheSignInProgram(t *testing.T) {
	if dir := signInChildDir(t); dir != "" {
		w := emptyBoardWorkspace(t)
		signInOnce(t, w, dir)
		if err := w.runRawTerminal(t.Context()); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := patientSignInDir(t)
	term := startSignInChild(t, dir)
	term.WaitFor("the Board", boardOnScreen)
	modes := term.ModesOn()
	putFile(t, dir, "go", "1")
	term.WaitText("SIGN IN HERE")
	for want := 1; want <= 2; want++ {
		term.Type(ptyharness.Ctrl('z'))
		term.WaitFor("the key", func(screen string) bool { return strings.Count(screen, "^Z") >= want })
		term.WaitFor("the program to be resumed", func(string) bool { return strings.Count(fileText(dir, "resumed"), "x") >= want })
		beats := len(fileText(dir, "beats"))
		term.WaitFor("the program to go on", func(string) bool { return len(fileText(dir, "beats")) >= beats+10 })
	}
	putFile(t, dir, "finish", "1")
	term.WaitText("CODE PLEASE")
	term.Type("open" + ptyharness.Enter)
	term.WaitFor("the Board after the sign-in", func(screen string) bool {
		return fileText(dir, "answer") != "" && boardOnScreen(screen) && slices.Equal(term.ModesOn(), modes)
	})
	if got := fileText(dir, "answer"); got != "codex is signed in." {
		t.Fatalf("after Ctrl+Z: %s", got)
	}
	leaveBoard(t, term)
}

// Marshal is told to end while the sign-in program has the terminal: the
// program ends with it, also one that ignores the request, and the terminal is
// given back.
func TestMarshalEndsDuringASignIn(t *testing.T) {
	if dir := signInChildDir(t); dir != "" {
		w := emptyBoardWorkspace(t)
		signInOnce(t, w, dir)
		if err := w.runRawTerminal(t.Context()); err != nil {
			t.Fatal(err)
		}
		putFile(t, dir, "left", "1")
		return
	}
	for _, program := range []string{"polite", "deaf"} {
		t.Run(program, func(t *testing.T) {
			dir := patientSignInDir(t)
			if program == "deaf" {
				putFile(t, dir, "deaf", "1")
			}
			term := startSignInChild(t, dir)
			term.WaitFor("the Board", boardOnScreen)
			putFile(t, dir, "go", "1")
			term.WaitText("SIGN IN HERE")
			if !signInRuns(t, dir) {
				t.Fatal("the running sign-in program is not found")
			}
			if err := syscall.Kill(term.Identity().PID, syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if code := term.Exit(); code != 0 || fileText(dir, "left") == "" {
				t.Fatalf("exit code %d, left in order %v\n%s", code, fileText(dir, "left") != "", term.Text())
			}
			waitForWorker(t, "the end of the sign-in program", func() bool { return !signInRuns(t, dir) })
			if on := term.ModesOn(); len(on) != 0 {
				t.Fatalf("terminal modes left on: %v", on)
			}
		})
	}
}

// Of two Boards on one host one signs in. The other keeps its Board, cannot
// open the same sign-in meanwhile, and can once it is over.
func TestSecondBoardDuringASignIn(t *testing.T) {
	if dir := signInChildDir(t); dir != "" {
		pair := attachedWindows(t)
		first, _ := pair.open(true)
		second, _ := pair.open(true)
		second.homeBoard = true
		second.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
		second.endOpening()
		try := func() string {
			_, err := second.signInHere(t.Context(), "codex")
			if err == nil {
				return "signed in"
			}
			return err.Error()
		}
		first.startBackground(first.workers.context(), func(ctx context.Context) {
			for ctx.Err() == nil && fileText(dir, "beats") == "" {
				time.Sleep(20 * time.Millisecond)
			}
			putFile(t, dir, "during", try())
			putFile(t, dir, "frame", plainFrame(second, 140, 40))
			status, err := second.cmd.Handle(ctx, "/goal create Asked meanwhile")
			if err != nil {
				status = "ERROR " + err.Error()
			}
			putFile(t, dir, "command", status)
			for ctx.Err() == nil && fileText(dir, "answer") == "" {
				time.Sleep(20 * time.Millisecond)
			}
			putFile(t, dir, "after", try())
		})
		signInOnce(t, first, dir)
		if err := first.runRawTerminal(t.Context()); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := patientSignInDir(t)
	term := startSignInChild(t, dir)
	term.WaitFor("the Board", boardOnScreen)
	putFile(t, dir, "go", "1")
	term.WaitText("SIGN IN HERE")
	term.WaitFor("the other Board", func(string) bool { return fileText(dir, "command") != "" })
	if got := fileText(dir, "during"); !strings.Contains(got, "already open in another terminal") {
		t.Errorf("the other Board during the sign-in: %s", got)
	}
	if got := fileText(dir, "frame"); !boardOnScreen(got) {
		t.Errorf("the other Board shows:\n%s", got)
	}
	if got := fileText(dir, "command"); !strings.Contains(got, "Goal saved.") {
		t.Errorf("the other Board's command: %s", got)
	}
	putFile(t, dir, "finish", "1")
	term.WaitText("CODE PLEASE")
	term.Type("open" + ptyharness.Enter)
	term.WaitFor("the end", func(screen string) bool { return fileText(dir, "after") != "" && boardOnScreen(screen) })
	if got := fileText(dir, "answer"); got != "codex is signed in." {
		t.Errorf("the sign-in: %s", got)
	}
	// The host lets it in now; this Board has no terminal of its own here.
	if got := fileText(dir, "after"); !strings.Contains(got, "interactive terminal") {
		t.Errorf("the other Board after the sign-in: %s", got)
	}
	leaveBoard(t, term)
}
