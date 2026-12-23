package webboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// TestConsoleRunsAdapter drives the Runs sheet through the page's own
// controller (app.js) and details reader against a real Board server.
func TestConsoleRunsAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	// The Board's own stop control comes first and carries the session's ID.
	stop := SettingCapability{Op: "run/stop", Target: Target{Kind: "run", ID: "session"}, RunID: "session", AttemptID: "board-work-control"}
	build := SettingCapability{Op: "manual/build", Target: Target{Kind: "run", ID: "run-a"}, TaskID: "T1", RunID: "run-a", AttemptID: "build"}
	manual := vm.Board{
		Top:  vm.TopBar{WorkMode: "manual", State: "RUNNING", Project: "shop", Run: "Short title"},
		Plan: vm.Plan{Title: "Parser plan"},
		Tasks: []vm.Task{
			{ID: "T1", Title: "Build parser", State: "failed", Writer: "codex", ManualAttempts: []marshal.ManualAttempt{
				{RunID: "run-a", TaskID: "T1", RequestID: "a", Stage: "build", Phase: "finished", Outcome: "failed"},
				{RunID: "run-a", TaskID: "T1", RequestID: "b", Stage: "build", Phase: "running"},
			}},
			{ID: "T2", Title: "Write docs", State: "waiting"},
		},
	}
	auto := manual
	auto.Top.WorkMode = "auto"
	other := manual
	other.Top.Project = "other"

	for _, c := range []struct {
		name  string
		board vm.Board
		caps  []SettingCapability
	}{
		{"manual", manual, []SettingCapability{stop, build}},
		{"ended", manual, []SettingCapability{stop}},
		{"auto", auto, []SettingCapability{stop}},
		{"lifecycle", manual, []SettingCapability{stop, build}},
		{"empty", vm.Board{Top: vm.TopBar{WorkMode: "manual", State: "READY"}}, []SettingCapability{stop}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			scope, commit := "run-a", "c1"
			if c.name == "empty" {
				scope = ""
			}
			start := func(b vm.Board) *Server {
				s, _, _ := startActing(t, b)
				s.ConfigureDetails(DetailsSource{
					Scope: func(context.Context) string { mu.Lock(); defer mu.Unlock(); return scope },
					Details: func(context.Context) RunDetails {
						mu.Lock()
						defer mu.Unlock()
						if scope == "" {
							return RunDetails{}
						}
						return RunDetails{Run: scope, Scope: scope, Tasks: []TaskEvidence{
							{Task: "T1", Title: "Build parser", State: "failed", Result: commit, RetainedPath: "/private/evidence",
								Checks: []string{"go test — not run", "Merge check not run"}, DiffSubject: "T1@" + commit},
							{Task: "old/T1", Title: "First parser", State: "returned", Verdict: "return",
								Reasons: []string{"Handle empty input"}, Checks: []string{"go vet — failed"}},
						}}
					},
					Diff: func(_ context.Context, subject, cursor string) (DiffPart, error) {
						mu.Lock()
						defer mu.Unlock()
						if subject != "T1@"+commit {
							return DiffPart{}, model.ErrPolicyDenied
						}
						if cursor == "" {
							return DiffPart{Text: "+first page", Next: "2"}, nil
						}
						return DiffPart{Text: "+second page"}, nil
					},
				})
				if err := s.ConfigureSettings(SettingsConfig{Store: freshSettingsStore(t), Source: func() SettingsState {
					return SettingsState{ProjectID: "project", Fence: "session", Capabilities: append([]SettingCapability(nil), c.caps...)}
				}}); err != nil {
					t.Fatal(err)
				}
				return s
			}
			// The page asks this to move the Board on, as a new result or run would.
			control := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if v := q.URL.Query().Get("run"); v != "" {
					scope = v
				}
				if v := q.URL.Query().Get("commit"); v != "" {
					commit = v
				}
			}))
			defer control.Close()
			s, second := start(c.board), start(other)
			out, err := exec.Command(node, "testdata/console-runs-adapter.cjs", c.name, control.URL, s.Addr(), s.token, second.Addr(), second.token).CombinedOutput()
			if err != nil {
				t.Fatalf("Runs adapter %s: %v\n%s", c.name, err, out)
			}
			if strings.Contains(string(out), s.token) {
				t.Fatal("the page printed its session")
			}
		})
	}
}
