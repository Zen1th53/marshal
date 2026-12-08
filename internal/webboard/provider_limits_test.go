package webboard

import (
	"encoding/json"
	"math"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestProviderLimitWireCompatibility(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 30, 0, 0, time.FixedZone("local", 5*60*60))
	left := 0.9
	invalid := math.NaN()
	board := vm.Board{
		Workers: []vm.Worker{{Provider: "codex", Facts: &vm.ProviderFacts{
			Installation: "Yes", Version: "1.2.3", SignIn: "No", AuthSource: "codex login status",
			VerifiedAt: now.Add(-time.Hour), VerifiedTill: now.Add(23 * time.Hour),
		}}},
		Limits: []vm.ProviderLimits{{Provider: "codex", From: "codex app-server", Account: "work",
			Label: "~/.codex-2", Plan: "Team", Email: "dev…@example.com", Dispatch: true,
			AsOf: now.Add(-time.Minute), ReadAt: now, Err: "Codex did not respond", Stale: true,
			Rows: []vm.LimitRow{
				{Label: "Daily", PercentLeft: 0, ExactLeft: &left, ResetsAt: now.Add(time.Minute),
					ObservedAt: now.Add(-time.Minute), Duration: 24 * time.Hour, Source: "codex app-server", Drives: true},
				{Label: "Invalid", PercentLeft: 0, ExactLeft: &invalid},
			},
		}},
	}
	data, err := encodeFrame(FromBoard(board))
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Limits []struct {
			Rows []struct{ PercentLeft int }
		}
	}
	if err := json.Unmarshal(data, &old); err != nil || len(old.Limits) != 1 || len(old.Limits[0].Rows) != 2 ||
		old.Limits[0].Rows[0].PercentLeft != 0 || old.Limits[0].Rows[1].PercentLeft != -1 {
		t.Fatalf("frame did not decode with integer percentLeft: %s, %v", data, err)
	}
	for _, field := range []string{
		`"from":"codex app-server"`, `"account":"work"`, `"asOf":"2026-12-01T10:29:00+05:00"`,
		`"readAt":"2026-12-01T10:30:00+05:00"`, `"err":"Codex did not respond"`, `"stale":true`, `"freshForSec":1800`,
		`"exactLeft":0.9`, `"label":"Daily"`, `"durationSec":86400`, `"resetsAt":"2026-12-01T10:31:00+05:00"`,
		`"label":"~/.codex-2"`, `"plan":"Team"`, `"email":"dev…@example.com"`, `"dispatch":true`,
		`"installation":"Yes"`, `"signIn":"No"`, `"verifiedTill":"2026-12-02T09:30:00+05:00"`,
	} {
		if !strings.Contains(string(data), field) {
			t.Errorf("frame missing %s: %s", field, data)
		}
	}
}

func TestProviderLimitsTickBetweenFrames(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for the provider limit clock")
	}
	if out, err := exec.Command(node, "testdata/provider-limits.cjs").CombinedOutput(); err != nil {
		t.Fatalf("provider limit clock: %v\n%s", err, out)
	}
}
