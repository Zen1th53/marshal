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
			doctorNow, parts := launchDoctor, v2ProbeParts
			launchDoctor = func(context.Context, string, doctor.Options) doctor.Report { return passReport() }
			t.Cleanup(func() { launchDoctor, v2ProbeParts = doctorNow, parts })

			var left atomic.Int64
			w := &Workspace{workDir: root, provSource: fakePickerProviders{}}
			w.usage.readFn = func(time.Time) []usage.Quota {
				return []usage.Quota{quotaLeft("codex", float64(left.Load()), time.Now().Add(3*time.Hour))}
			}
			var starts atomic.Int64
			w.afterLaunchCheck(func() { starts.Add(1) })
			w.runLaunchCheck(t.Context())
			if !w.pickerOpen() || starts.Load() != 0 {
				t.Fatalf("screen %v, chat starts %d with no engine that can plan", w.pickerOpen(), starts.Load())
			}

			// Each of the two waits at its first look at PATH.
			var calls atomic.Int64
			reached := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			goOn := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			v2ProbeParts.lookPath = func(name string) (string, error) {
				if n := calls.Add(1) - 1; n < 2 {
					close(reached[n])
					<-goOn[n]
				}
				return exec.LookPath(name)
			}
			left.Store(94)
			looked := make(chan struct{})
			go func() { defer close(looked); w.choosePlannerNow(t.Context()) }()
			<-reached[0]
			if !w.handlePickerKey(KeyEvent{Type: KeyRune, Rune: 'r'}) || w.pickerOpen() {
				t.Fatal("r did not start the check again")
			}
			<-reached[1]
			if lookFirst {
				close(goOn[0])
				<-looked
				close(goOn[1])
			} else {
				close(goOn[1])
				chatWaitFor(t, "the check", w.launchSettled)
				close(goOn[0])
				<-looked
			}
			w.workers.wg.Wait()
			if got := project.SavedPlanner(root); got != "codex" {
				t.Fatalf("the engine is %q", got)
			}
			if n := starts.Load(); n != 1 || w.pickerOpen() || !w.launchSettled() {
				t.Fatalf("the chat started %d times, screen open %v, settled %v", n, w.pickerOpen(), w.launchSettled())
			}
		})
	}
}
