//go:build linux || darwin

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/testutil/ptyharness"
)

// signInHost is a host that names the sign-in program and writes down what it
// is told about the end. With dies it is gone by then.
type signInHost struct {
	control.Client
	dir  string
	dies bool
}

func (signInHost) Subscribe(context.Context, control.Cursor) (control.Subscription, error) {
	return nil, api.ErrRuntimeNotRunning
}

func (h signInHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	switch op := c.Operation.(type) {
	case control.BeginSignIn:
		return control.SessionReply{SignIn: &control.SignInHandover{ID: "sign-in", Program: "codex", Arguments: []control.Ref{"login"}}}, nil
	case control.EndSignIn:
		if h.dies {
			return control.SessionReply{}, api.ErrRuntimeNotRunning
		}
		data, _ := json.Marshal(op)
		return control.SessionReply{}, os.WriteFile(filepath.Join(h.dir, "told"), data, 0o600)
	}
	return control.SessionReply{}, api.ErrRuntimeNotRunning
}

// The sign-in program waits for a line. As long as it runs, it holds the pipe
// "alive" open.
const waitingSignIn = `#!/bin/sh
if [ "$2" = status ]; then
  if [ -f "@DIR/in" ]; then echo "Logged in"; exit 0; fi
  echo "Not logged in" >&2; exit 1
fi
[ "$*" = login ] || exit 1
exec 9> "@DIR/alive"
echo "WAITING HERE"
read -r code
touch "@DIR/in"
`

// The window is closed, or its host dies, while the owner signs in. A closed
// window ends the program and tells the host; without a host the sign-in still
// counts and the Board comes back.
func TestSignInIsInterrupted(t *testing.T) {
	if dir := os.Getenv("SIGNIN_CUT_DIR"); dir != "" {
		t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		w, _ := receiptTestWorkspace(t, "sign-in-cut")
		w.homeBoard = true
		w.executionClient = signInHost{dir: dir, dies: os.Getenv("SIGNIN_CUT") == "host"}
		w.terminal = NewTerminal(os.Stdin, os.Stdout)
		w.screen = NewScreen(w.terminal)
		w.uiEvents = make(chan func(), 64)
		answered := make(chan struct{})
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			defer close(answered)
			answer, err := w.signInProgramHere(ctx, "codex")
			w.mu.RLock()
			activity := w.state.LastOutput
			w.mu.RUnlock()
			_ = os.WriteFile(filepath.Join(dir, "answer"), []byte(fmt.Sprintf("%s|%v|%s", answer, err, activity)), 0o600)
		})
		err := w.runRawTerminal(t.Context())
		w.Close()
		<-answered
		_ = os.WriteFile(filepath.Join(dir, "left"), []byte(fmt.Sprint(err)), 0o600)
		return
	}

	for _, tc := range []string{"window", "host"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "bin"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "bin", "codex"), []byte(strings.ReplaceAll(waitingSignIn, "@DIR", dir)), 0o700); err != nil {
				t.Fatal(err)
			}
			// The program may run in a space of its own, where its process number
			// means nothing here. The pipe tells in both cases whether it runs.
			if err := syscall.Mkfifo(filepath.Join(dir, "alive"), 0o600); err != nil {
				t.Fatal(err)
			}
			pipe, err := syscall.Open(filepath.Join(dir, "alive"), syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(pipe)
			runs := func() bool {
				n, err := syscall.Read(pipe, make([]byte, 1))
				if n != 0 && err != syscall.EAGAIN {
					t.Fatalf("the sign-in program's pipe: %d, %v", n, err)
				}
				return err == syscall.EAGAIN
			}
			term := ptyharness.Start(t, ptyharness.Options{Cols: 140, Rows: 40, Timeout: 20 * time.Second,
				Env: append(os.Environ(), "SIGNIN_CUT_DIR="+dir, "SIGNIN_CUT="+tc, "MARSHAL_WEB_OPEN=0", "CODEX_HOME="+dir)},
				os.Args[0], "-test.run=^TestSignInIsInterrupted$")
			read := func(name string) string {
				var data []byte
				term.WaitFor(name, func(string) bool {
					data, _ = os.ReadFile(filepath.Join(dir, name))
					return len(data) > 0
				})
				return string(data)
			}
			term.WaitText("WAITING HERE")
			if !runs() {
				t.Fatal("the sign-in program does not run")
			}

			if tc == "window" {
				if err := syscall.Kill(term.Identity().PID, syscall.SIGHUP); err != nil {
					t.Fatal(err)
				}
				if left := read("left"); left != "<nil>" {
					t.Fatalf("the window did not leave in order: %s", left)
				}
				if runs() {
					t.Fatal("the sign-in program goes on without its window")
				}
				var told control.EndSignIn
				if err := json.Unmarshal([]byte(read("told")), &told); err != nil || told.Handover != "sign-in" || told.Finished {
					t.Fatalf("the host was told %+v, %v", told, err)
				}
				return
			}

			term.Type("code" + ptyharness.Enter)
			answer := read("answer")
			if !strings.HasPrefix(answer, "codex is signed in.|<nil>|") ||
				!strings.Contains(answer, "Marshal's host could not check codex's sign-in now; it is checked when codex is used next.") {
				t.Fatalf("after the sign-in: %s", answer)
			}
			term.WaitFor("the Board", func(screen string) bool {
				return strings.Contains(screen, "waits on you") && !strings.Contains(screen, "own program")
			})
			if err := syscall.Kill(term.Identity().PID, syscall.SIGHUP); err != nil {
				t.Fatal(err)
			}
			read("left")
		})
	}
}
