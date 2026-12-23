package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Claude Code no longer writes cachedUsageUtilization to .claude.json. It
// reports its limits in its stream-json output instead, as a
// rate_limit_event whose rate_limit_info.unifiedWindows carries each
// window's utilization and reset time. MARSHAL records the latest such event
// it sees from any Claude it runs, and readClaude falls back to it.

// ClaudeRateLimitCache is where the latest Claude rate_limit_event is kept.
func ClaudeRateLimitCache() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "marshal", "claude-rate-limits.json")
}

type claudeRateLimitRecord struct {
	RecordedAt time.Time                       `json:"recorded_at"`
	Windows    map[string]claudeRateLimitEntry `json:"windows"`
}

type claudeRateLimitEntry struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    int64    `json:"resetsAt"`
	Status      string   `json:"status"`
}

// RecordClaudeRateLimit keeps line when it is a Claude stream-json
// rate_limit_event. Any other line costs one byte search.
func RecordClaudeRateLimit(line []byte) {
	if !bytes.Contains(line, []byte(`"rate_limit_event"`)) {
		return
	}
	recordClaudeRateLimitAt(line, time.Now(), ClaudeRateLimitCache())
}

var logClaudeEventDecode, logClaudeEventWrite sync.Once

func recordClaudeRateLimitAt(line []byte, now time.Time, path string) {
	if path == "" {
		return
	}
	var event struct {
		Type string `json:"type"`
		Info struct {
			Windows map[string]claudeRateLimitEntry `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(line), &event); err != nil {
		logClaudeEventDecode.Do(func() { slog.Warn("invalid Claude rate-limit event JSON") })
		return
	}
	if event.Type != "rate_limit_event" || len(event.Info.Windows) == 0 {
		return
	}
	data, err := json.Marshal(claudeRateLimitRecord{RecordedAt: now.UTC(), Windows: event.Info.Windows})
	if err != nil {
		return
	}
	if err := writeProviderCache(path, data); err != nil {
		logClaudeEventWrite.Do(func() { slog.Warn("could not write Claude rate-limit cache", "cause", err) })
		return
	}
	// An earlier version kept turn rates here; nothing reads them any more.
	_ = os.Remove(filepath.Join(filepath.Dir(path), "claude-turn-rates.json"))
}

// ClaudeWindow converts a window as Claude Code reports it: the used part of 1
// and the reset in Unix seconds. ok is false when either cannot be true.
func ClaudeWindow(label string, utilization *float64, resetsAt int64) (w Window, ok bool) {
	if resetsAt <= 0 || utilization == nil || math.IsNaN(*utilization) || *utilization < 0 || *utilization > 1.5 {
		return Window{}, false
	}
	used := float64(100 * min(1, *utilization)) // Round before subtracting, including on architectures with fused multiply-add.
	return Window{Label: label, LeftPercent: 100 - used, ResetsAt: time.Unix(resetsAt, 0)}, true
}

// readClaudeEvents is the quota from the recorded rate_limit_event, with
// ok false when there is none.
func readClaudeEvents(now time.Time, path string) (Quota, bool) {
	q := Quota{Provider: "claude", ReadAt: now}
	if path == "" {
		return q, false
	}
	data, err := readQuotaFile(path, maxQuotaResponse)
	if errors.Is(err, os.ErrNotExist) {
		return q, false
	}
	if err != nil {
		q.Reason, q.Err = ReasonMalformed, "Could not read Claude's rate-limit cache."
		return q, false
	}
	var rec claudeRateLimitRecord
	if json.Unmarshal(data, &rec) != nil || rec.RecordedAt.IsZero() || rec.RecordedAt.After(now.Add(claudeClockSkew)) {
		q.Reason, q.Err = ReasonMalformed, "Invalid Claude rate-limit cache JSON or timestamp."
		return q, false
	}
	for _, kl := range []struct{ key, label string }{{"five_hour", "5h"}, {"seven_day", "wk"}} {
		e, ok := rec.Windows[kl.key]
		if !ok {
			continue
		}
		window, ok := ClaudeWindow(kl.label, e.Utilization, e.ResetsAt)
		if !ok {
			q.Reason, q.Err = ReasonMalformed, "Invalid Claude rate-limit event window."
			continue
		}
		q.Windows = append(q.Windows, window.At(now))
		q.Known = true
	}
	if !q.Known {
		return q, false
	}
	if now.Sub(rec.RecordedAt) >= staleAfter {
		return Quota{Provider: "claude", ReadAt: now, Reason: ReasonStale}, false
	}
	q.Reason, q.From = "", "claude usage report"
	q.AsOf = rec.RecordedAt
	q.Stale = now.Sub(rec.RecordedAt) >= FreshFor
	return q, true
}
