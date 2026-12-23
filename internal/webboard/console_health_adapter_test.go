package webboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

// healthAdapterBoard is the Board state the Console Limits and Host adapter
// test steps through.
type healthAdapterBoard struct {
	mu         sync.Mutex
	board      vm.Board
	binding    int // the provider state the Recheck action is bound to; 0 offers none
	generation atomic.Uint64
	asked      atomic.Int64 // explicit limits reads the server was asked for
}

func (h *healthAdapterBoard) settings() SettingsState {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{}}
	if h.binding > 0 {
		s.Capabilities = append(s.Capabilities, SettingCapability{Op: "team/provider.verify", Target: Target{"team", "codex"}, AttemptID: fmt.Sprintf("state-%d", h.binding)})
	}
	return s
}

// refresh completes the first read and fails the later ones.
func (h *healthAdapterBoard) refresh() []app.LimitRefresh {
	done := make(chan app.LimitRefreshResult, 1)
	if h.asked.Add(1) == 1 {
		done <- app.LimitRefreshResult{Changed: true}
	} else {
		done <- app.LimitRefreshResult{Err: errors.New("the provider did not answer")}
	}
	return []app.LimitRefresh{{Label: "~/.codex-2", Result: done}}
}

func (h *healthAdapterBoard) step(name string, src *boardSource) bool {
	h.mu.Lock()
	switch name {
	case "read":
		// A fresh reading after the reset.
		now := time.Now()
		limits := append([]vm.ProviderLimits(nil), h.board.Limits...)
		limits[0].State, limits[0].AsOf = vm.LimitUsable, now
		limits[0].Rows = []vm.LimitRow{{Window: "weekly", PercentLeft: 100, ResetsAt: now.Add(7 * 24 * time.Hour), Source: "codex app-server", Drives: true}}
		h.board.Limits, h.board.Now = limits, now
	case "rebind":
		h.binding++
	case "no-actions":
		h.binding = 0
	case "gauges":
		h.board.System.CPUPct, h.board.System.TempC = 20, 45
	default:
		h.mu.Unlock()
		return false
	}
	board := h.board
	h.mu.Unlock()
	h.generation.Add(1)
	src.set(board)
	// The server samples the Board once per frame interval.
	time.Sleep(frameEvery + 50*time.Millisecond)
	return true
}

// TestConsoleHealthAdapter drives the Console Limits and Host adapter against
// a running Board server: its frames, its event stream, its action preview
// and its explicit limits read.
func TestConsoleHealthAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	every := vitalsEvery
	vitalsEvery = 300 * time.Millisecond
	t.Cleanup(func() { vitalsEvery = every })

	now := time.Now()
	h := &healthAdapterBoard{binding: 1, board: vm.Board{
		Now:    now,
		Top:    vm.TopBar{Project: "example"},
		System: vm.System{CPUPct: 10, MemPct: 40, DiskPct: 55, TempC: -1},
		Workers: []vm.Worker{{Provider: "codex", Facts: &vm.ProviderFacts{
			Installation: "Yes", SignIn: "Yes", VerifiedAt: now, VerifiedTill: now.Add(time.Hour),
		}}, {Provider: "claude"}, {Provider: "agy"}, {Provider: "opencode"}},
		Limits: []vm.ProviderLimits{
			{Provider: "codex", Label: "~/.codex", Account: "/home/private-account", Plan: "Team", Dispatch: true, State: vm.LimitOut, From: "codex app-server", AsOf: now,
				Rows: []vm.LimitRow{{Window: "weekly", PercentLeft: 0, ResetsAt: now.Add(10*time.Minute + 30*time.Second), Drives: true}}},
			{Provider: "codex", Label: "~/.codex-2", Plan: "Plus", State: vm.LimitUsable, From: "codex app-server", AsOf: now,
				Rows: []vm.LimitRow{{Window: "5h", PercentLeft: 63, ResetsAt: now.Add(150 * time.Minute), Drives: true}}},
			{Provider: "claude", Email: usage.MaskEmail("sample.person@example.invalid"), Plan: "Max", Dispatch: true, State: vm.LimitUsable, AsOf: now,
				Rows: []vm.LimitRow{{Window: "5h", PercentLeft: 40, ResetsAt: now.Add(time.Hour), Drives: true}}},
			// Neither program is there; only one of them left an old reading.
			{Provider: "agy", Model: "gemini-4-neon-high", Dispatch: true, State: vm.LimitNotInstalled, AsOf: now.Add(-48 * time.Hour), Stale: true},
			{Provider: "opencode", Dispatch: true, State: vm.LimitNotInstalled},
		},
	}}
	s, src, _ := startActing(t, h.board)
	if err := s.ConfigureSettings(SettingsConfig{Store: freshSettingsStore(t), Source: h.settings, Revision: h.generation.Load}); err != nil {
		t.Fatal(err)
	}
	s.ConfigureLimitsRefresh(h.refresh)
	// The test's own control line: it moves the Board between page reads.
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		name := q.URL.Query().Get("step")
		if name == "asked" {
			fmt.Fprint(w, h.asked.Load())
			return
		}
		if !h.step(name, src) {
			http.Error(w, "unknown step", http.StatusBadRequest)
		}
	}))
	t.Cleanup(control.Close)
	readOnly := startTest(t, func() vm.Board { return vm.Board{Top: vm.TopBar{Project: "example"}} })
	args, err := json.Marshal(map[string]string{
		"board": "http://" + s.Addr(), "token": s.token, "control": control.URL,
		"readOnly": "http://" + readOnly.Addr(), "readOnlyToken": readOnly.token,
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "testdata/console-health-adapter.cjs", string(args))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Console health adapter: %v\n%s", err, out)
	}
}
