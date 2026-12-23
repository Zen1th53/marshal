package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// A hot machine lowers what Auto starts and nothing that Manual starts, in
// both editions. In Manual the owner is told; in Auto the start waits.
func TestManualHostGuardOnlyWarns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, r, s := manualOrderRuntime(t)
	polling, play := tracedPolling(t)
	r.pollingService.Store(polling)
	s.LaneCap = polling.HostLaneCap
	play(calmReading(), 40)
	hot := calmReading()
	hot.temp = 96
	play(hot, 40)

	for _, mode := range []marshal.WorkMode{marshal.WorkModeAuto, marshal.WorkModeManual} {
		settings := marshal.DefaultSettings()
		settings.WorkMode = mode
		_, configured := marshal.EffectiveWorkerLimits(settings)
		lowered := HotWorkerCap(configured)
		if lowered >= configured {
			t.Fatalf("the test needs a cap that heat lowers, got %d", configured)
		}
		run := marshal.Run{Settings: settings}
		next := marshal.Task{PlanTaskID: "next", Worker: "codex"}
		fill := func(n int) {
			run.Tasks = nil
			for i := range n {
				run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: "running-" + string(rune('a'+i)), Worker: "codex", State: marshal.Dispatched})
			}
		}
		manual := mode == marshal.WorkModeManual
		fill(lowered)
		adm, _, _ := s.recoveryAdmission(t.Context(), run, next, nil, time.Now())
		undo, err := s.reserveRecoveryStart(t.Context(), "run", run, next, "")
		if err == nil {
			undo()
		}
		if adm.Allowed != manual || (err == nil) != manual {
			t.Errorf("%s with %d of %d running on a hot machine: %+v, %v", mode, lowered, configured, adm, err)
		}
		if n := s.hostLaneCap(run, configured); (n == configured) != manual {
			t.Errorf("%s may use %d of %d on a hot machine", mode, n, configured)
		}
		var notes []string
		s.warnManualHost(run, "build of next", func(line string) { notes = append(notes, line) })
		if manual && (len(notes) != 1 || !strings.Contains(notes[0], "CPU at 96 °C") || !strings.Contains(notes[0], "Consider fewer workers")) || !manual && len(notes) != 0 {
			t.Errorf("%s warnings: %q", mode, notes)
		}
	}
}

// The whole build path: a second Manual build starts beside a running one
// although the host would allow one worker, with one warning for the order.
func TestManualBuildStartsOnAHotMachine(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("this edition builds in Manual one step at a time")
	}
	ctx, r, s := manualOrderRuntime(t)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, s.ProjectID, settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	goal, err := r.CommandCreateGoal(ctx, CommandEnvelope{
		ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-hot", IdempotencyKey: "hot",
	}, "Write two files")
	if err != nil {
		t.Fatal(err)
	}
	installFixtureCLI(t, "codex", "")
	strongFixtureProviders(t, r, s, "codex")
	proposal, err := json.Marshal(map[string]any{
		"goal_id": goal.ID, "goal_revision": goal.Revision,
		"draft": json.RawMessage(`{"tasks":[
			{"id":"a","title":"write a.txt","criteria":["a.txt exists"],"paths":["a.txt"],"worker":"codex","mode":"native","checks":[{"command":"test -f a.txt","criteria":["a.txt exists"]}]},
			{"id":"b","title":"write b.txt","criteria":["b.txt exists"],"paths":["b.txt"],"worker":"codex","mode":"native","checks":[{"command":"test -f b.txt","criteria":["b.txt exists"]}]}
		]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	runID, _, err := r.ManualTasks(ctx, s, "hot", goal, "", proposal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, runID); err != nil {
		t.Fatal(err)
	}
	polling, play := tracedPolling(t)
	r.pollingService.Store(polling)
	play(calmReading(), 40)
	hot := calmReading()
	hot.temp = 96
	play(hot, 40)
	s.LaneCap = func(int) int { return 1 }

	started, release := make(chan struct{}), make(chan struct{})
	worker := s.Drivers["worker"].(manualTestWorker)
	runWorker := worker.Run
	worker.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if req.Task.PlanTaskID == "a" {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return runWorker(ctx, req)
	}
	s.Drivers["codex"] = worker
	build := func(ctx context.Context, taskID string) error {
		_, rev, err := s.load(ctx, runID)
		if err != nil {
			return err
		}
		_, err = r.ManualRunStage(ctx, s, runID, rev, "build", taskID)
		return err
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- build(ctx, "a")
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("the first build ended early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitManualBuildSetup(t, s, runID)
	warnings := 0
	hooked := WithManualBuildHooks(ctx, nil, func(note string) {
		if strings.Contains(note, "CPU at 96 °C") {
			warnings++
		}
	})
	if err := build(hooked, "b"); err != nil {
		t.Fatalf("a hot machine held the owner's build: %v", err)
	}
	if warnings != 1 {
		t.Fatalf("%d warnings for one build, want 1", warnings)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
