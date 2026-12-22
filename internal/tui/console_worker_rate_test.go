package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func workerRateFixture(provider string) (flowIn, execution.ProviderObservation) {
	task := marshal.Task{PlanTaskID: "T1", Worker: provider, Mode: marshal.Native, State: marshal.Merged,
		ResultCommit: "result", EvidenceAttemptBase: 2}
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Reviewing,
		Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{task}}
	p := newMarshalPanel("run", provider, run, "")
	p.Board = boardmodel.Project(boardmodel.Snapshot{RunID: p.RunID, Run: run, Workers: []boardmodel.Worker{
		{ID: provider + "-1", Provider: provider, TaskID: task.PlanTaskID},
	}}, nil)
	tokens, ms := int64(75), int64(2000)
	return flowIn{hasRun: true, panel: p, run: run, v: boardVisual{board: p.Board}}, execution.ProviderObservation{
		RunID: p.RunID, TaskID: task.PlanTaskID, Provider: provider, TimingBasis: "unknown",
		Usage: execution.ProviderUsage{Reported: true, CompletionTokens: &tokens, ModelMs: &ms, DurationMs: 90000},
	}
}

func workerRateRecord(t *testing.T, o execution.ProviderObservation) marshal.CommandRecord {
	t.Helper()
	raw, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	return marshal.CommandRecord{Command: execution.NativeWorkerObservationCommand, Output: string(raw) + execution.ProviderObservationRecordSuffix}
}

func loadWorkerRate(t *testing.T, in *flowIn, h marshal.HandIn) {
	t.Helper()
	calls := 0
	in.panel.workerRates = readWorkerRates(t.Context(), func(_ context.Context, run, task string, attempt int) (store.MarshalRecord[marshal.HandIn], error) {
		calls++
		if run != "run" || task != "T1" || attempt != 3 {
			t.Fatalf("unexpected lookup %q %q %d", run, task, attempt)
		}
		return store.MarshalRecord[marshal.HandIn]{Value: h}, nil
	}, in.panel)
	if calls != 1 {
		t.Fatalf("got %d hand-in reads", calls)
	}
}

func checkWorkerRateRow(t *testing.T, in flowIn, want string) {
	t.Helper()
	b := vm.Board{Lanes: flowLanes(in)}
	if len(b.Lanes.Items) != 1 || (b.Lanes.Items[0].Rate == nil) != (want == "") {
		t.Fatalf("unexpected projection %+v", b.Lanes.Items)
	}
	for _, cols := range []int{80, 120} {
		st := pageState{runPalette: &CommandPalette{consoleStatus: &consoleStatus{}}}
		page := strings.Join(renderHomePage(boardVisual{}, b, homePageRun, &st, cols, 40), "\n")
		if !strings.Contains(page, b.Lanes.Items[0].Name) || (want == "" && strings.Contains(page, "t/s")) ||
			(want != "" && strings.Count(page, want) != 1) {
			t.Fatalf("Run at %d, want rate %q:\n%s", cols, want, page)
		}
	}
}

func TestConsoleWorkerRateRunRow(t *testing.T) {
	for _, provider := range []string{"claude", "agy"} {
		in, o := workerRateFixture(provider)
		want := "last task 38 t/s"
		if provider == "agy" {
			*o.Usage.CompletionTokens = 1
			want = "last task <1 t/s"
		}
		h := marshal.HandIn{Worker: provider, Provider: provider, Mode: marshal.Native, ResultCommit: "result",
			RuntimeObserved: []marshal.CommandRecord{workerRateRecord(t, o)}}
		loadWorkerRate(t, &in, h)
		checkWorkerRateRow(t, in, want)
	}
}

func TestConsoleWorkerRateUnknown(t *testing.T) {
	for _, name := range []string{"missing", "wrong task", "wrong run", "wrong provider", "old result", "no model time",
		"no tokens", "unreported", "split", "duplicate", "check", "cut", "invalid rate"} {
		t.Run(name, func(t *testing.T) {
			in, o := workerRateFixture("claude")
			h := marshal.HandIn{Worker: "claude", Provider: "claude", Mode: marshal.Native, ResultCommit: "result"}
			switch name {
			case "wrong task":
				o.TaskID = "T2"
			case "wrong run":
				o.RunID = "other"
			case "wrong provider":
				o.Provider = "agy"
			case "old result":
				h.ResultCommit = "old"
			case "no model time":
				o.Usage.ModelMs = nil
			case "no tokens":
				o.Usage.CompletionTokens = nil
			case "unreported":
				o.Usage.Reported = false
			case "invalid rate":
				*o.Usage.CompletionTokens = 2000000
			case "split":
				first := o
				first.Usage.ModelMs = nil
				h.RuntimeObserved = append(h.RuntimeObserved, workerRateRecord(t, first))
				o.Usage.CompletionTokens = nil
			case "duplicate":
				h.RuntimeObserved = append(h.RuntimeObserved, workerRateRecord(t, o))
			case "check":
				h.CheckResults = []marshal.CheckResult{{}}
			}
			r := workerRateRecord(t, o)
			if name == "cut" {
				r.Output = strings.TrimSuffix(r.Output, execution.ProviderObservationRecordSuffix)
			}
			if name != "missing" {
				h.RuntimeObserved = append(h.RuntimeObserved, r)
			}
			loadWorkerRate(t, &in, h)
			checkWorkerRateRow(t, in, "")
		})
	}
}

func TestConsoleWorkerRateSnapshotChanges(t *testing.T) {
	for _, name := range []string{"stale", "retry", "redispatched", "active", "review", "new lane", "other task", "other run", "manual review", "history", "different panel"} {
		t.Run(name, func(t *testing.T) {
			in, o := workerRateFixture("claude")
			loadWorkerRate(t, &in, marshal.HandIn{Worker: "claude", Provider: "claude", Mode: marshal.Native, ResultCommit: "result",
				RuntimeObserved: []marshal.CommandRecord{workerRateRecord(t, o)}})
			checkWorkerRateRow(t, in, "last task 38 t/s")
			b := &in.v.board
			switch name {
			case "stale":
				b.Stale = true
			case "retry":
				in.run.Tasks[0].EvidenceAttemptBase++
			case "redispatched":
				b.Events = []events.Event{{RunID: "run", TaskID: "T1", Type: events.EventTypeMarshalTaskDispatched}}
			case "active":
				b.Lanes[0].State = boardmodel.LaneWorking
			case "review":
				b.Lanes[0].State = boardmodel.LaneReview
			case "manual review":
				b.ManualReviewing = map[string]bool{"T1": true}
			case "history":
				in.lastRun = true
			case "different panel":
				in.panel.RunID = "other"
			case "new lane":
				b.Lanes[0].Worker = "claude-2"
			case "other task":
				b.Lanes[0].TaskID = "T2"
			case "other run":
				b.Run.ID = "other"
			}
			checkWorkerRateRow(t, in, "")
		})
	}
}

func workerRateStore(t *testing.T, in flowIn, o execution.ProviderObservation, attempt int) *store.Store {
	t.Helper()
	st, _ := webSettingsTestStore(t)
	if _, err := st.SetMarshalRun(t.Context(), "project", o.RunID, in.run, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetMarshalTask(t.Context(), o.RunID, in.run.Tasks[0], 0); err != nil {
		t.Fatal(err)
	}
	h := marshal.HandIn{Worker: o.Provider, Provider: o.Provider, Mode: marshal.Native, ResultCommit: "result",
		RuntimeObserved: []marshal.CommandRecord{workerRateRecord(t, o)}}
	if _, err := st.SetMarshalHandIn(t.Context(), o.RunID, o.TaskID, attempt, h); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestConsoleWorkerRatePublication(t *testing.T) {
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	w.v2m.running = true
	w.crashAsk.once.Do(func() {})
	in, o := workerRateFixture("claude")
	st := workerRateStore(t, in, o, 3)
	p := in.panel

	// Supply an idle lane at the projection boundary. The heartbeat source
	// itself drops a worker on exit and must never create a history row.
	p.workerRates = readWorkerRates(t.Context(), st.GetMarshalHandIn, p)
	w.setMarshalPanel(p)
	b := w.webBoardFrame()
	w.openHomePage(homePageRun)
	check := func(want bool) {
		t.Helper()
		page := strings.Join(renderHomePage(boardVisual{}, b, homePageRun, &w.boardUI.homePageState, 120, 40), "\n")
		if strings.Contains(page, "last task 38 t/s") != want {
			t.Fatalf("Console selected = %t, Run page:\n%s", want, page)
		}
		items := webboard.FromBoard(b).Lanes.Items
		if len(items) != 1 || items[0].Rate == nil || *items[0].Rate != 38 {
			t.Fatalf("Web lost the published rate: %+v", items)
		}
	}
	check(false)
	w.palette.consoleStatus = &consoleStatus{}
	check(true)
	w.palette.consoleStatus = nil
	check(false)

	// Re-publishing a copy without a service must clear the old figure.
	m := w.marshalSession()
	m.mu.Lock()
	m.runID, m.service = p.RunID, nil
	m.mu.Unlock()
	next := *p
	w.marshalPublish(m, p.RunID, &next)
	checkWorkerRateRow(t, w.flowInputs(), "")
	if len(p.workerRates) != 1 {
		t.Fatal("republication mutated the previous snapshot")
	}

	m.mu.Lock()
	m.service = &app.MarshalService{Store: st, ProjectID: "project"}
	m.mu.Unlock()
	now := boardNow()
	beats := []app.WorkerBeat{{RunID: p.RunID, TaskID: o.TaskID, Worker: o.Provider, Started: now, Beat: now}}
	w.beatSource = func(string) []app.WorkerBeat { return beats }
	publish := func() vm.Lanes {
		copy := *p
		w.marshalPublish(m, p.RunID, &copy)
		return flowLanes(w.flowInputs())
	}
	if lanes := publish(); len(lanes.Items) != 1 || lanes.Items[0].Rate != nil {
		t.Fatalf("live heartbeat inherited a rate: %+v", lanes)
	}
	beats = nil
	if lanes := publish(); len(lanes.Items) != 0 {
		t.Fatalf("ended heartbeat left a synthetic row: %+v", lanes)
	}
}

func TestConsoleWorkerRateMissingAttempt(t *testing.T) {
	in, o := workerRateFixture("claude")
	st := workerRateStore(t, in, o, 2)
	in.panel.workerRates = readWorkerRates(t.Context(), st.GetMarshalHandIn, in.panel)
	checkWorkerRateRow(t, in, "")
}
