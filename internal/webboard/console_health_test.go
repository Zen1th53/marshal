package webboard

import (
	"bytes"
	"os/exec"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Exercise the same adapter against the real frame encoder in both editions.
func TestConsoleHealth(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for Console health checks")
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	left := 0.9
	credits := 2
	frame, err := encodeFrame(FromBoard(vm.Board{
		Now:    now,
		System: vm.System{CPUPct: 0, MemPct: 56, DiskPct: -1, TempC: -1},
		Workers: []vm.Worker{{Provider: "codex", Facts: &vm.ProviderFacts{
			Installation: "Yes", SignIn: "Yes", VerifiedAt: now, VerifiedTill: now.Add(time.Hour),
		}}},
		Limits: []vm.ProviderLimits{{
			Provider: "codex", Dispatch: true, Plan: "Team", Email: usage.MaskEmail("sample@example.invalid"),
			State: vm.LimitUsable, ResetCredits: &credits, ReadAt: now.Add(-2 * time.Minute),
			AsOf: now, From: "codex app-server", Rows: []vm.LimitRow{
				{Window: "5h", ExactLeft: &left, ResetsAt: now.Add(time.Hour)},
				{Window: "weekly", PercentLeft: -1},
			},
		}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "testdata/console-health.cjs", "--frame")
	cmd.Stdin = bytes.NewReader(frame)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Console health checks failed: %v\n%s", err, out)
	}
}
