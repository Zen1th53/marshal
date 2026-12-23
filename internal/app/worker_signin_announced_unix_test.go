//go:build linux || darwin

package app

import (
	"strings"
	"testing"
	"time"
)

// A worker process says that its sign-in is refused and then only waits. The
// owner is told once, while it runs. One that goes on working is not reported.
func TestWaitingWorkerProcessAnnouncesItsSignIn(t *testing.T) {
	const refusal = "echo 'not logged in' >&2; "
	for name, tc := range map[string]struct {
		script string
		want   int
	}{
		"waits":   {refusal + "sleep 60", 1},
		"goes on": {refusal + "sleep 1; echo working; sleep 60", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newHostNativeTransport(&Runtime{})
			defer n.Close()
			told := make(chan NativeAgentRecord, 4)
			wrapped := n.TaskDriver(shellWorker(tc.script), NativeTaskOptions{Root: t.TempDir(),
				AuthFailure: func(_, text string) bool { return strings.Contains(text, "not logged in") },
				SignInWaits: func(r NativeAgentRecord) { told <- r }})
			h, err := wrapped.Launch(t.Context(), attemptTestRequest(t))
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(signInQuiet + 5*time.Second)
			if _, _, done := h.Outcome(); done {
				t.Fatal("the worker has ended")
			}
			if len(told) != tc.want {
				t.Fatalf("told %d times, want %d", len(told), tc.want)
			}
			if tc.want == 1 {
				if r := <-told; r.TaskID != "a" || r.RunID != "run" {
					t.Errorf("told about %+v", r)
				}
			}
		})
	}
}
