//go:build !governed

package app

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// machineNotes keeps the warnings about the machine that an order got.
type machineNotes struct {
	mu    sync.Mutex
	lines []string
}

func (n *machineNotes) hook(ctx context.Context) context.Context {
	return WithManualBuildHooks(ctx, nil, func(line string) {
		if strings.Contains(line, "The machine is") {
			n.mu.Lock()
			n.lines = append(n.lines, line)
			n.mu.Unlock()
		}
	})
}

func (n *machineNotes) all() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.lines...)
}

// heatable gives the run a machine whose temperature the test sets.
func (m manualParallelRun) heatable() (heat func()) {
	polling, play := tracedPolling(m.t)
	m.r.pollingService.Store(polling)
	play(calmReading(), 40)
	return func() {
		hot := calmReading()
		hot.temp = 96
		play(hot, 40)
	}
}

func TestManualReviewOnAHotMachineStartsWithOneLine(t *testing.T) {
	m, first, _ := manualParallelFixture(t)
	if reply, err := m.stage("build", first); err != nil {
		t.Fatalf("%s: %v", reply, err)
	}
	m.heatable()()
	var notes machineNotes
	hooked := m
	hooked.ctx = notes.hook(m.ctx)
	if reply, err := hooked.stage("review", first); err != nil || !strings.Contains(reply, "accept") {
		t.Fatalf("the review did not run: %q, %v", reply, err)
	}
	if lines := notes.all(); len(lines) != 1 || lines[0] != "The machine is hot: CPU at 96 °C. The review of "+first+" starts as you ordered. Consider fewer workers until it cools." {
		t.Errorf("the owner reads %q", lines)
	}
}

// A build waits for a place among the workers. The machine gets hot meanwhile, and
// the owner is told when the build starts, not while it waits.
func TestManualBuildThatWaitedWarnsOnceAtItsStart(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	heat := m.heatable()
	held := holdManualBuilds(m.service, first, second)
	settings, err := m.r.Store().GetMarshalSettings(m.ctx, m.r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.ProviderLimits.Codex = 1
	if _, _, err := m.r.Store().CommitMarshalSettings(m.ctx, m.r.ProjectID(), settings.Value, settings.Revision, "owner"); err != nil {
		t.Fatal(err)
	}
	builtFirst := m.start("build", first)
	held.waitEntered(t, "build of "+first)
	waitManualBuildSetup(t, m.service, m.runID)

	var notes machineNotes
	waiting := make(chan string, 8)
	queued := m
	queued.ctx = notes.hook(WithManualBuildQueue(WithMarshalChatOrder(m.ctx), TaskCommandDigest(m.task(second)), func(reason string) { waiting <- reason }))
	builtSecond := queued.start("build", second)
	if got := manualAnswer(t, "the waiting build", waiting); !strings.Contains(got, "codex worker cap of 1") {
		t.Fatalf("it waits for %q", got)
	}
	heat()
	if lines := notes.all(); len(lines) != 0 {
		t.Errorf("warned before the start: %q", lines)
	}
	held.free(first)
	held.waitEntered(t, "build of "+second)
	held.free(second)
	for what, out := range map[string]<-chan string{first: builtFirst, second: builtSecond} {
		if got := manualAnswer(t, "build of "+what, out); !strings.HasSuffix(got, "|<nil>") {
			t.Fatalf("build of %s: %s", what, got)
		}
	}
	if lines := notes.all(); len(lines) != 1 || !strings.Contains(lines[0], "The build of "+second+" starts as you ordered") {
		t.Errorf("the owner reads %q", lines)
	}
}

// The worker of a build crashed and another one goes on with the same order. The
// owner gave one order, so he is told about the machine once.
func TestManualBuildStartedAgainWarnsOnce(t *testing.T) {
	m, first, _ := manualParallelFixture(t)
	m.heatable()()
	base := m.service.Drivers["codex"].(manualTestWorker).Governed
	var starts atomic.Int32
	worker := base
	worker.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if starts.Add(1) == 1 {
			return nil, model.WorkerCrash
		}
		return base.Run(ctx, req)
	}
	m.service.Drivers["codex"] = manualTestWorker{worker}
	var notes machineNotes
	hooked := m
	hooked.ctx = notes.hook(m.ctx)
	if reply, err := hooked.stage("build", first); err != nil {
		t.Fatalf("%s: %v", reply, err)
	}
	if starts.Load() != 2 {
		t.Fatalf("%d workers were started, want 2", starts.Load())
	}
	if lines := notes.all(); len(lines) != 1 {
		t.Errorf("the owner reads %q", lines)
	}
}
