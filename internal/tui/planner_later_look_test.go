//go:build linux

package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The launch screen is open because no engine can plan. One can by now: the
// Board's own later look finds it while the owner presses r. Whichever of the
// two is first, the engine is chosen, the screen is gone and the chat that
// waited starts once.
func TestCheckAgainWhileTheLaterLookRuns(t *testing.T) {
	for _, lookFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "the look ends first", false: "r ends first"}[lookFirst], func(t *testing.T) {
			root := newLaunchRepo(t)
			git, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			only := t.TempDir()
			if err := os.Symlink(git, filepath.Join(only, "git")); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", only)
			t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
			installPickerStubs(t, "codex")
			doctorNow := launchDoctor
			launchDoctor = func(context.Context, string, doctor.Options) doctor.Report { return passReport() }
			t.Cleanup(func() { launchDoctor = doctorNow })

			// Each of the two waits when it has read the limits, before it
			// chooses.
			var left, calls atomic.Int64
			var gate atomic.Bool
			reached := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			goOn := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			over := make(chan struct{})
			t.Cleanup(func() { close(over) })
			wait := func(what string, done <-chan struct{}) {
				t.Helper()
				select {
				case <-done:
				case <-time.After(30 * time.Second):
					t.Fatalf("%s did not come", what)
				}
			}
			w := &Workspace{workDir: root, provSource: fakePickerProviders{}}
			w.usage.readFn = func(time.Time) []usage.Quota {
				read := []usage.Quota{quotaLeft("codex", float64(left.Load()), time.Now().Add(3*time.Hour))}
				if !gate.Load() {
					return read
				}
				if n := calls.Add(1) - 1; n < 2 {
					close(reached[n])
					select {
					case <-goOn[n]:
					case <-over:
					}
				}
				return read
			}
			var starts atomic.Int64
			w.afterLaunchCheck(func() { starts.Add(1) })
			w.runLaunchCheck(t.Context())
			if !w.pickerOpen() || starts.Load() != 0 {
				t.Fatalf("screen %v, chat starts %d with no engine that can plan", w.pickerOpen(), starts.Load())
			}

			// The first check also looks at the engines in the background, and
			// that look may choose by itself. It is over before the two begin.
			settled := func(what string) {
				t.Helper()
				ended := make(chan struct{})
				go func() { defer close(ended); w.workers.wg.Wait() }()
				wait(what, ended)
			}
			settled("the end of the first check")

			left.Store(94)
			gate.Store(true)
			looked := make(chan struct{})
			go func() { defer close(looked); w.choosePlannerNow(t.Context()) }()
			wait("the look", reached[0])
			if !w.handlePickerKey(KeyEvent{Type: KeyRune, Rune: 'r'}) || w.pickerOpen() {
				t.Fatal("r did not start the check again")
			}
			wait("the check", reached[1])
			if lookFirst {
				close(goOn[0])
				wait("the end of the look", looked)
				close(goOn[1])
			} else {
				close(goOn[1])
				chatWaitFor(t, "the check", w.launchSettled)
				close(goOn[0])
				wait("the end of the look", looked)
			}
			settled("the end of both")
			if got := project.SavedPlanner(root); got != "codex" {
				t.Fatalf("the engine is %q", got)
			}
			if n := starts.Load(); n != 1 || w.pickerOpen() || !w.launchSettled() {
				t.Fatalf("the chat started %d times, screen open %v, settled %v", n, w.pickerOpen(), w.launchSettled())
			}
		})
	}
}
