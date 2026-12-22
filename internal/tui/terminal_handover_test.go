//go:build linux || darwin

package tui

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/ptyharness"
)

// signInStandIn asks for a code the first time, waits for Ctrl+C the second,
// and dies with the terminal in disorder the third.
const signInStandIn = `#!/bin/sh
if [ "$2" = status ]; then
  if [ -f "@DIR/in" ]; then echo "Logged in"; exit 0; fi
  echo "Not logged in" >&2; exit 1
fi
[ "$*" = login ] || exit 1
echo x >> "@DIR/runs"
case $(wc -l < "@DIR/runs" | tr -d ' ') in
1) stty -echo; echo "CODE PLEASE"; read -r code; stty echo
   [ "$code" = "@CODE" ] || exit 3
   touch "@DIR/in";;
2) echo "WAITING HERE"; sleep 60;;
3) stty raw -echo; printf '\033[?1049h\033[?1000hBROKEN'; kill -9 $$;;
esac
`

// The sign-in program has the terminal alone: every typed byte arrives there
// and nowhere else, its Ctrl+C does not end Marshal, and the Board comes back
// whole however the program ends.
func TestSignInProgramHasTheTerminalAlone(t *testing.T) {
	dir := os.Getenv("SIGNIN_DIR")
	if dir != "" {
		// Set here: the test program takes the providers off its PATH first.
		t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		w := emptyBoardWorkspace(t)
		w.terminal = NewTerminal(os.Stdin, os.Stdout)
		w.uiEvents = make(chan func(), 64)
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			for _, name := range []string{"1", "2", "3"} {
				for ctx.Err() == nil {
					if _, err := os.Stat(filepath.Join(dir, "go"+name)); err == nil {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				answer, err := w.signInHere(ctx, "codex")
				if err != nil {
					answer = "ERROR " + err.Error()
				}
				_ = os.WriteFile(filepath.Join(dir, "answer"+name), []byte(answer), 0o600)
			}
		})
		if err := w.runRawTerminal(t.Context()); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "work"), []byte(w.workDir), 0o600)
		_ = filepath.WalkDir(w.workDir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if data, _ := os.ReadFile(path); strings.Contains(string(data), os.Getenv("SIGNIN_CODE")) {
					t.Errorf("the typed code is in %s", path)
				}
			}
			return nil
		})
		return
	}

	dir = t.TempDir()
	const code = "marked-q-7431"
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "codex"), []byte(strings.NewReplacer("@DIR", dir, "@CODE", code).Replace(signInStandIn)), 0o700); err != nil {
		t.Fatal(err)
	}
	term := ptyharness.Start(t, ptyharness.Options{Cols: 140, Rows: 40, Timeout: 20 * time.Second,
		Env: append(os.Environ(), "SIGNIN_DIR="+dir, "SIGNIN_CODE="+code, "MARSHAL_WEB_OPEN=0",
			"CODEX_HOME="+dir)},
		os.Args[0], "-test.run=^TestSignInProgramHasTheTerminalAlone$")
	boardUp := func(screen string) bool {
		return strings.Contains(screen, "MARSHAL") && !strings.Contains(screen, "own program")
	}
	term.WaitFor("the Board", boardUp)
	modes := term.ModesOn()
	run := func(n string) { _ = os.WriteFile(filepath.Join(dir, "go"+n), nil, 0o600) }
	answer := func(n string) string {
		var data []byte
		term.WaitFor("the end of sign-in "+n, func(string) bool {
			data, _ = os.ReadFile(filepath.Join(dir, "answer"+n))
			return len(data) > 0
		})
		term.WaitFor("the Board after sign-in "+n, func(s string) bool {
			return boardUp(s) && slices.Equal(term.ModesOn(), modes)
		})
		return string(data)
	}

	run("1")
	term.WaitFor("the program's question", func(screen string) bool {
		if early, err := os.ReadFile(filepath.Join(dir, "answer1")); err == nil {
			t.Fatalf("the sign-in ended without its program: %s", early)
		}
		return strings.Contains(screen, "CODE PLEASE")
	})
	if on := term.ModesOn(); len(on) != 0 {
		t.Fatalf("the program found the terminal with %v switched on", on)
	}
	term.Type(code + ptyharness.Enter)
	if got := answer("1"); got != "codex is signed in." {
		t.Fatalf("after the sign-in: %s", got)
	}
	if strings.Contains(term.Text(), code) {
		t.Fatal("the typed code is on the Board")
	}

	_ = os.Remove(filepath.Join(dir, "in"))
	run("2")
	term.WaitText("WAITING HERE")
	term.Type(ptyharness.Ctrl('c'))
	if got := answer("2"); !strings.HasPrefix(got, "ERROR") || !strings.Contains(got, "not signed in") {
		t.Fatalf("after Ctrl+C: %s", got)
	}

	run("3")
	if got := answer("3"); !strings.HasPrefix(got, "ERROR") {
		t.Fatalf("after a crash: %s", got)
	}

	term.Type(ptyharness.Ctrl('c'))
	time.Sleep(300 * time.Millisecond)
	term.Type(ptyharness.Ctrl('c'))
	if code := term.Exit(); code != 0 {
		t.Fatalf("exit code %d\n%s", code, term.Text())
	}
}
