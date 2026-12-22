package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// claudeSwitch is a clean home with a counted stand-in for the sign-in read.
type claudeSwitch struct {
	reads  atomic.Int64
	during func() // runs inside each sign-in read
}

func newClaudeSwitch(t *testing.T) *claudeSwitch {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	for _, name := range []string{"MARSHAL_NO_USAGE_PROBES", "CLAUDE_CONFIG_DIR", "CLAUDE_SECURESTORAGE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN",
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_PROFILE",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		t.Setenv(name, "")
	}
	c := &claudeSwitch{}
	previous := readClaudeLive
	readClaudeLive = func(_ context.Context, now time.Time, _, _ string) usage.Quota {
		c.reads.Add(1)
		if c.during != nil {
			c.during()
		}
		return usage.Quota{Provider: "claude", Known: true, AsOf: now, ReadAt: now, From: "Claude subscription", Windows: []usage.Window{
			{Label: "5h", LeftPercent: 40, ResetsAt: now.Add(time.Hour)},
			{Label: "wk", LeftPercent: 30, ResetsAt: now.Add(48 * time.Hour)},
		}}
	}
	t.Cleanup(func() { readClaudeLive = previous })
	return c
}

func (c *claudeSwitch) set(t *testing.T, value string) {
	t.Helper()
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settingscatalog.ApplyPreference(path, settingscatalog.ReadClaudeLimitsKey, value, "owner", p.Revision); err != nil {
		t.Fatal(err)
	}
}

// claudeService is what a new Marshal process builds, with Claude's job alone.
func claudeService(t *testing.T) (*PollingService, QuotaJob) {
	t.Helper()
	for _, job := range providerQuotaJobsIn(t.TempDir(), userHomeDir()) {
		if job.Provider == "claude" {
			return NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}}), job
		}
	}
	t.Fatal("no Claude job")
	return nil, QuotaJob{}
}

// writeClaudeReport stores a report as Claude Code itself writes it, with the
// 5-hour window only.
func writeClaudeReport(t *testing.T, at time.Time) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"cachedUsageUtilization": map[string]any{
		"fetchedAtMs": at.UnixMilli(),
		"utilization": map[string]any{"five_hour": map[string]any{"utilization": 25, "resets_at": at.Add(3 * time.Hour).Format(time.RFC3339)}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usage.ClaudeConfigFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func claudeQuota(t *testing.T, s *PollingService) usage.Quota {
	t.Helper()
	q, ok := usage.DispatchQuota(s.Quotas(), "claude")
	if !ok {
		t.Fatal("no Claude quota")
	}
	return q
}

func TestClaudeSignInIsNotReadWhileOff(t *testing.T) {
	c := newClaudeSwitch(t)
	c.set(t, "off")
	// Each service stands for a new start: the choice is read from disk.
	for range 2 {
		s, job := claudeService(t)
		for range 3 {
			s.readQuota(t.Context(), 0, job, nil)
		}
		local := job
		local.Read = job.localRead
		s.readQuota(t.Context(), 0, local, nil)
		if q := claudeQuota(t, s); q.Known || q.Err != "" || len(q.Windows) != 0 {
			t.Fatalf("limits without any report = %+v, want unknown", q)
		}
	}
	if n := c.reads.Load(); n != 0 {
		t.Fatalf("the sign-in was used %d times while off", n)
	}
	c.set(t, "on")
	s, job := claudeService(t)
	s.readQuota(t.Context(), 0, job, nil)
	if q := claudeQuota(t, s); c.reads.Load() != 1 || !q.Known || len(q.Windows) != 2 {
		t.Fatalf("on: %d reads, %+v", c.reads.Load(), q)
	}
}

// Claude Code's own report is older than the dropped figures and has one window.
// It must replace them, and nothing of them may remain.
func TestTurningClaudeReadOffDropsItsFigures(t *testing.T) {
	c := newClaudeSwitch(t)
	s, job := claudeService(t)
	s.readQuota(t.Context(), 0, job, nil)
	if q := claudeQuota(t, s); !q.Known {
		t.Fatalf("on: %+v", q)
	}
	if job.localChanged() {
		t.Fatal("nothing changed, yet the job wants another read")
	}
	writeClaudeReport(t, time.Now().Add(-time.Minute))
	c.set(t, "off")
	if !job.localChanged() {
		t.Fatal("the running job did not notice the switch")
	}
	local := job
	local.Read = job.localRead
	s.readQuota(t.Context(), 0, local, nil)
	if q := claudeQuota(t, s); q.Known || len(q.Windows) != 0 || q.Err != "" || q.Stale {
		t.Fatalf("figures kept after off: %+v", q)
	}
	if !job.localChanged() {
		t.Fatal("the local report is not read next")
	}
	s.readQuota(t.Context(), 0, local, nil)
	q := claudeQuota(t, s)
	if !q.Known || q.From != "claude config" || q.Err != "" || len(q.Windows) != 1 || q.Windows[0].LeftPercent != 75 {
		t.Fatalf("local report = %+v", q)
	}
	if job.localChanged() || c.reads.Load() != 1 {
		t.Fatalf("still changing, or read again: %d reads", c.reads.Load())
	}
}

func TestClaudeReadInFlightIsDroppedWhenTurnedOff(t *testing.T) {
	c := newClaudeSwitch(t)
	c.during = func() { c.set(t, "off") }
	s, job := claudeService(t)
	s.readQuota(t.Context(), 0, job, nil)
	if q := claudeQuota(t, s); q.Known || len(q.Windows) != 0 {
		t.Fatalf("figures of a read that ended after off: %+v", q)
	}
}

// The local reports may belong to another account than the one in use, exactly
// as for the sign-in read.
func TestClaudeOffNeverShowsAnotherAccount(t *testing.T) {
	for name, reason := range map[string]string{
		"ANTHROPIC_API_KEY":       usage.NotExposed,
		"CLAUDE_CODE_USE_BEDROCK": usage.NotExposed,
		"CLAUDE_CODE_OAUTH_TOKEN": usage.ReasonNotReported,
	} {
		t.Run(name, func(t *testing.T) {
			c := newClaudeSwitch(t)
			c.set(t, "off")
			writeClaudeReport(t, time.Now())
			t.Setenv(name, "synthetic")
			s, job := claudeService(t)
			s.readQuota(t.Context(), 0, job, nil)
			if q := claudeQuota(t, s); q.Known || q.Reason != reason || q.Email != "" || c.reads.Load() != 0 {
				t.Fatalf("%d reads, %+v", c.reads.Load(), q)
			}
		})
	}
}

// A running Marshal follows the switch in both directions without a restart.
func TestRunningPollerFollowsClaudeSwitch(t *testing.T) {
	c := newClaudeSwitch(t)
	s, _ := claudeService(t)
	s.Start(t.Context())
	t.Cleanup(s.Stop)
	wait := func(what string, cond func(usage.Quota) bool) {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); !cond(claudeQuota(t, s)); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s: %+v", what, claudeQuota(t, s))
			}
		}
	}
	wait("the first read", func(q usage.Quota) bool { return q.Known })
	c.set(t, "off")
	wait("the figures to go", func(q usage.Quota) bool { return !q.Known })
	reads := c.reads.Load()
	writeClaudeReport(t, time.Now())
	wait("Claude Code's report", func(q usage.Quota) bool { return q.From == "claude config" })
	if got := c.reads.Load(); got != reads {
		t.Fatalf("the sign-in was used %d times after off", got-reads)
	}
	c.set(t, "on")
	wait("the read to resume", func(q usage.Quota) bool { return q.From == "Claude subscription" })
}
