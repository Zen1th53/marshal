package webboard

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/store"
)

// autoAdapterServer is a real Board server with run controls offered, and a
// log of what reached its sink.
type autoAdapterServer struct {
	s   *Server
	mu  sync.Mutex
	got []Action
}

func (a *autoAdapterServer) taken() []Action {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Action(nil), a.got...)
}

func startAutoAdapterServer(t *testing.T, project string, b vm.Board, caps []SettingCapability, reply Result) *autoAdapterServer {
	t.Helper()
	st := freshSettingsStore(t)
	s, _, _ := startActing(t, b)
	a := &autoAdapterServer{s: s}
	s.sink = func(_ context.Context, act Action) Result {
		a.mu.Lock()
		a.got = append(a.got, act)
		a.mu.Unlock()
		if act.Command == nil {
			return reply
		}
		return act.Commit(func() Result {
			if err := st.StartWebRequest(context.Background(), *act.Command, act.Command.AttemptID); err != nil {
				return Result{Status: "refused"}
			}
			_ = st.FinishWebRequest(context.Background(), *act.Command, store.WebReceipt{RequestID: act.Command.RequestID, Status: "applied", Code: "applied", Effects: []string{"run-command"}})
			return Result{Status: "done"}
		})
	}
	if err := s.ConfigureSettings(SettingsConfig{Store: st, Source: func() SettingsState {
		return SettingsState{ProjectID: project, Fence: "session", Capabilities: append([]SettingCapability(nil), caps...)}
	}}); err != nil {
		t.Fatal(err)
	}
	return a
}

func autoStages(current int, skipped ...int) []vm.Stage {
	var out []vm.Stage
	for i, name := range []string{"goal", "reqs", "design", "arch", "tasks", "build", "review", "merge"} {
		s := vm.Stage{Name: name, State: "todo"}
		switch {
		case i < current:
			s.State = "done"
		case i == current:
			s.State, s.Note = "current", "1/3"
		}
		for _, k := range skipped {
			if k == i {
				s.State = "skipped"
			}
		}
		out = append(out, s)
	}
	return out
}

// Run controls as the Board offers them to the page.
var autoRunCaps = []SettingCapability{
	{Op: "run/stop", Target: Target{Kind: "run", ID: "run"}, RunID: "run", AttemptID: "board-work-control"},
	{Op: "run/chat.send", Target: Target{Kind: "run", ID: "run"}, RunID: "run", AttemptID: "chat"},
}

// TestConsoleAutoAdapter drives the Auto goal component through the page's
// own controller (app.js) against real Board servers over loopback, then
// checks what the Board actually received.
func TestConsoleAutoAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	working := vm.Board{
		Top:     vm.TopBar{WorkMode: "auto", State: "RUNNING", Run: "run"},
		NowLine: vm.NowLine{Work: "Building the parser."},
		Plan:    vm.Plan{Title: "Build the parser", Done: 1, Total: 3, Stages: autoStages(5)},
		Activity: []vm.Event{
			{Kind: "review", Text: "T1 accepted", Detail: "check not run"},
			{Kind: "plan", Text: "Plan approved"},
		},
	}
	decision := working
	decision.Decision = &vm.Decision{Kind: "requirements", Title: "Confirm the requirements", Summary: "Three requirements for the parser.",
		Revision: "req-1", Choices: []vm.Choice{{ID: "requirements.confirm", Key: "y", Label: "Confirm requirements"}}}
	paused := working
	paused.Top.State = "PAUSED"
	paused.Paused = &vm.Paused{Kind: "stopped", Title: "Paused", Cause: "Stopped by the owner.", Revision: "pause-1",
		Actions: []vm.Key{{Key: "y", Label: "continue"}}}
	done := working
	done.Top.State = "DONE"
	done.LastRun = true
	done.NowLine = vm.NowLine{Work: "Delivered to main.", VerificationNext: "Run the parser checks before relying on it."}
	done.Plan.Stages = autoStages(8, 6)
	next := done
	next.LastRun = false
	next.NowLine = vm.NowLine{Work: "1 of 1 tasks merged · delivered to main"}
	next.Plan = vm.Plan{Title: "1 task", Done: 1, Total: 1, Stages: autoStages(8)}
	next.Decision = &vm.Decision{Kind: "next", Title: "What next?", Summary: "Done: 1 of 1 task verified and merged.", Revision: "next:run",
		Choices: []vm.Choice{{ID: "card.choose", Value: "next:n", Key: "⏎", Label: "new goal"}}}
	idle := next
	idle.Decision = nil
	manual := working
	manual.Top.WorkMode = "manual"
	workMode := SettingCapability{Op: "settings/set", Target: Target{Kind: "setting", ID: "work-mode"}, Values: []string{"auto", "manual"}}

	inbox := working
	inbox.Decision = &vm.Decision{Kind: "inbox", Title: "Permission needed", Revision: "inbox:1", Choices: []vm.Choice{
		{ID: "inbox.decide", Key: "a", Label: "allow once", Value: "allow"},
		{ID: "inbox.return", Key: "r", Label: "return with a reason"},
	}}
	architecture := working
	architecture.Decision = &vm.Decision{Kind: "architecture", Title: "Review the architecture", Revision: "arch-1",
		Choices: []vm.Choice{{ID: "architecture.open", Key: "o", Label: "Open review"}}}
	delivery := working
	delivery.Decision = &vm.Decision{Kind: "delivery", Title: "Deliver the result?", Revision: "delivery-1", Choices: []vm.Choice{
		{ID: "from-you.decide", Value: "allow", Key: "y", Label: "Deliver"},
		{ID: "from-you.decide", Value: "defer", Key: "n", Label: "Not now"},
	}}
	failed := working
	failed.Top.State = "FAILED"
	failed.NowLine = vm.NowLine{Work: "The parser build failed."}
	taskReturn := SettingCapability{Op: "task/return", Target: Target{Kind: "task", ID: "T1"}, RunID: "run", AttemptID: "attempt-2"}
	closeRun := SettingCapability{Op: "run/close", Target: Target{Kind: "run", ID: "run"}, RunID: "run", AttemptID: "close"}
	choosing := working
	choosing.Top.ChooseWorkMode = true
	sent := Result{Status: "sent", Text: "Sent."}
	question := Result{Status: "done", Text: "Why?", Confirm: &Confirm{Label: "Confirm return", Prompt: "Why?", Text: true}}
	gone := Result{Status: "refused", Text: "That request is no longer pending."}

	type server struct {
		project string
		board   vm.Board
		caps    []SettingCapability
		reply   Result
	}
	for _, c := range []struct {
		name    string
		servers []server
		check   func(t *testing.T, got [][]Action)
	}{
		{"working", []server{{"project", working, autoRunCaps, sent}}, func(t *testing.T, got [][]Action) {
			var ops []string
			for _, a := range got[0] {
				switch {
				case a.Command != nil:
					ops = append(ops, a.Command.Op)
				default:
					ops = append(ops, a.Kind+":"+a.Text)
				}
			}
			want := "run/stop,run/chat.send,say:/goal parse YAML too"
			if strings.Join(ops, ",") != want {
				t.Fatalf("Board received %v, want %s", ops, want)
			}
		}},
		{"decision", []server{{"project", decision, autoRunCaps, sent}}, func(t *testing.T, got [][]Action) {
			if len(got[0]) != 1 || got[0][0].Choice != "requirements.confirm" || got[0][0].Revision != "req-1" {
				t.Fatalf("Board received %+v, want one bound requirements.confirm", got[0])
			}
		}},
		{"architecture", []server{{"project", architecture, autoRunCaps, sent}}, func(t *testing.T, got [][]Action) {
			if len(got[0]) != 1 || got[0][0].Choice != "architecture.open" || got[0][0].Revision != "arch-1" {
				t.Fatalf("Board received %+v, want one bound architecture.open", got[0])
			}
		}},
		{"delivery", []server{{"project", delivery, append([]SettingCapability{taskReturn}, autoRunCaps...), sent}}, func(t *testing.T, got [][]Action) {
			var values []string
			for _, a := range got[0] {
				if a.Command != nil || a.Choice != "from-you.decide" || a.Revision != "delivery-1" {
					t.Fatalf("Board received %+v, want only delivery choices", a)
				}
				values = append(values, a.Value)
			}
			if strings.Join(values, ",") != "defer,allow" {
				t.Fatalf("delivery values %v, want defer then allow", values)
			}
		}},
		{"handin", []server{{"project", working, []SettingCapability{taskReturn, closeRun}, sent}}, func(t *testing.T, got [][]Action) {
			if len(got[0]) != 2 || got[0][0].Command == nil || got[0][1].Command == nil {
				t.Fatalf("Board received %+v, want a return and a close", got[0])
			}
			back, end := got[0][0].Command, got[0][1].Command
			if back.Op != "task/return" || back.RunID != "run" || back.AttemptID != "attempt-2" || !strings.Contains(back.Value, "Handle empty input") {
				t.Fatalf("return %+v is not bound to the hand-in and its reason", back)
			}
			if end.Op != "run/close" || end.AttemptID != "close" {
				t.Fatalf("close %+v is not bound to its control", end)
			}
		}},
		{"failed", []server{{"project", failed, autoRunCaps, sent}}, func(t *testing.T, got [][]Action) {
			if len(got[0]) != 0 {
				t.Fatalf("Board received %+v from a failed run's view", got[0])
			}
		}},
		{"inbox", []server{{"project", inbox, nil, question}}, func(t *testing.T, got [][]Action) {
			if len(got[0]) != 1 || got[0][0].Choice != "inbox.return" || got[0][0].Confirmed {
				t.Fatalf("Board received %+v, want one unconfirmed inbox.return", got[0])
			}
		}},
		{"refused", []server{{"project", inbox, nil, gone}}, func(t *testing.T, got [][]Action) {
			if len(got[0]) != 1 {
				t.Fatalf("Board received %+v, want one refused request", got[0])
			}
		}},
		{"empty", []server{{"project", vm.Board{Top: vm.TopBar{WorkMode: "auto", State: "READY"}}, nil, sent}, {"project", choosing, autoRunCaps, sent}, {"project", vm.Board{}, nil, sent}}, func(*testing.T, [][]Action) {}},
		{"paused", []server{{"project", paused, autoRunCaps, sent}}, func(t *testing.T, got [][]Action) {
			if len(got[0]) != 1 || got[0][0].Choice != "pause/continue" {
				t.Fatalf("Board received %+v, want one pause/continue", got[0])
			}
		}},
		{"done", []server{{"project", done, append([]SettingCapability{workMode}, autoRunCaps...), sent}}, func(t *testing.T, got [][]Action) {
			if len(got[0]) != 0 {
				t.Fatalf("a mode preview reached the sink: %+v", got[0])
			}
		}},
		{"next", []server{{"project", next, []SettingCapability{workMode}, sent}, {"project", idle, []SettingCapability{workMode}, sent}}, func(t *testing.T, got [][]Action) {
			for i, g := range got {
				if len(g) != 1 || g[0].Kind != "say" || g[0].Text != "Add a --version flag" {
					t.Fatalf("server %d received %+v, want the next goal once", i, g)
				}
			}
		}},
		{"lifecycle", []server{{"project", working, autoRunCaps, sent}, {"other-project", working, autoRunCaps, sent}, {"project", manual, autoRunCaps, sent}}, func(t *testing.T, got [][]Action) {
			for i, g := range got {
				if len(g) != 0 {
					t.Fatalf("server %d received %+v after stale, replaced or disposed views", i, g)
				}
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := []string{"testdata/console-auto-adapter.cjs", c.name}
			var started []*autoAdapterServer
			for _, s := range c.servers {
				a := startAutoAdapterServer(t, s.project, s.board, s.caps, s.reply)
				started = append(started, a)
				args = append(args, a.s.Addr(), a.s.token)
			}
			out, err := exec.Command(node, args...).CombinedOutput()
			if err != nil {
				t.Fatalf("Auto adapter %s: %v\n%s", c.name, err, out)
			}
			got := make([][]Action, len(started))
			for i, a := range started {
				got[i] = a.taken()
			}
			c.check(t, got)
		})
	}
}
