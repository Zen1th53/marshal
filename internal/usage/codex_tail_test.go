package usage

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func tailReport(used float64, at time.Time, id string) string {
	limit := ""
	if id != "" {
		limit = fmt.Sprintf(`"limit_id":%q,"normal_model_slug":"gpt-6.2-%s",`, id, id)
	}
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{%s"plan_type":"pro","primary":{"used_percent":%g,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":%g,"window_minutes":10080,"resets_at":%d}}}}`+"\n",
		at.Format(time.RFC3339Nano), limit, used, now.Add(time.Hour).Unix(), used/2, now.Add(72*time.Hour).Unix())
}

func tailModel(model string) string {
	return fmt.Sprintf(`{"type":"turn_context","payload":{"model":%q}}`+"\n", model)
}

func appendTo(t *testing.T, path, data string, mod time.Time) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

// legacyReports is the reader before the per-file tails, kept verbatim:
// one 256 KB tail scan per file and a second one for the model.
func legacyReports(now time.Time, files []rolloutFile) (Quota, map[string]Quota) {
	readRollout := func(file rolloutFile) (map[string]Quota, Quota, error) {
		diagnostic := Quota{Reason: ReasonNotReported}
		reports := make(map[string]Quota)
		_, err := lastLineWith(file.path, `"rate_limits"`, func(line []byte) bool {
			id, report, valid := codexLogReport(line)
			switch {
			case !valid:
				if id == "" && diagnostic.Reason == ReasonNotReported {
					diagnostic = report
				}
			case report.AsOf.IsZero() && (now.Before(file.mod) || now.Sub(file.mod) >= staleAfter):
				if id == "" && diagnostic.Reason == ReasonNotReported {
					diagnostic = Quota{Reason: ReasonStale}
				}
			default:
				reports[id] = mergeCodexReports(reports[id], report)
			}
			return false
		})
		return reports, diagnostic, err
	}
	q := Quota{Provider: "codex", From: "codex session log", ReadAt: now, Reason: ReasonNoFile}
	reports := make(map[string]Quota)
	var mainPath string
	for _, f := range files {
		fileReports, diagnostic, err := readRollout(f)
		if err != nil {
			continue
		}
		for id, report := range fileReports {
			current, found := reports[id]
			if id == "" && (!found || report.AsOf.After(current.AsOf)) {
				mainPath = f.path
			}
			reports[id] = mergeCodexReports(current, report)
		}
		if q.Reason == ReasonNoFile || q.Reason == ReasonNotReported {
			q.Reason, q.Windows = diagnostic.Reason, diagnostic.Windows
		}
	}
	if best, found := reports[""]; found {
		q.Windows, q.Known, q.Reason, q.AsOf = best.Windows, best.Known, best.Reason, best.AsOf
		q.Stale = codexWindowsStale(q.Windows, now)
		q.Plan, q.PlanAsOf = best.Plan, best.PlanAsOf
		if q.Known {
			q.Model = lastModel(mainPath)
		}
	}
	return q, reports
}

func sameRead(t *testing.T, step string, tails *rolloutTails, dir string) {
	t.Helper()
	gotQ, gotLogs := rolloutReportsFrom(now, rollouts(dir), tails)
	for _, ref := range []struct {
		name string
		read func(time.Time, []rolloutFile) (Quota, map[string]Quota)
	}{{"a full tail read", func(now time.Time, files []rolloutFile) (Quota, map[string]Quota) {
		return rolloutReportsFrom(now, files, nil)
	}}, {"the previous reader", legacyReports}} {
		wantQ, wantLogs := ref.read(now, rollouts(dir))
		if !reflect.DeepEqual(gotQ, wantQ) || !reflect.DeepEqual(gotLogs, wantLogs) {
			t.Fatalf("%s: incremental read differs from %s\n got %+v\n     %+v\nwant %+v\n     %+v", step, ref.name, gotQ, gotLogs, wantQ, wantLogs)
		}
	}
}

// Appended bytes are parsed alone, and the result equals a full tail read
// after every append, including appends that cut a line, push earlier
// reports out of the tail window, and mix other buckets, invalid reports and
// model changes.
func TestRolloutTailMatchesFullReadOverAppends(t *testing.T) {
	dir := t.TempDir()
	path := place(t, dir, "2026/11/08", "rollout-2026-11-08T17-00-00-s1.jsonl", nil, now.Add(-time.Hour))
	var tails rolloutTails
	rng := rand.New(rand.NewPCG(1, 2))
	pending := ""
	for i := range 400 {
		var line string
		switch rng.IntN(8) {
		case 6:
			line = `{"type":"event_msg","payload":{"rate_limits":{"primary":{"used_percent":5,"window_minutes":300,"resets_at":` + fmt.Sprint(now.Add(time.Hour).Unix()) + `}}}}` + "\n"
		case 0:
			line = tailReport(float64(rng.IntN(100)), now.Add(-time.Duration(400-i)*time.Second), "")
		case 1:
			line = tailReport(float64(rng.IntN(100)), now.Add(-time.Duration(400-i)*time.Second), "bengalfox")
		case 2:
			line = `{"type":"event_msg","payload":{"rate_limits":{"primary":{"used_percent":"x"}}}}` + "\n"
		case 3:
			line = tailModel(fmt.Sprintf("gpt-6.%d-sol", rng.IntN(5)))
		case 4:
			line = `{"type":"response_item","payload":{"text":"` + strings.Repeat("y", rng.IntN(40<<10)) + `"}}` + "\n"
		default:
			line = `{"type":"event_msg","payload":{"type":"agent_message"}}` + "\n"
		}
		pending += line
		// Write a random prefix of what is pending: lines are often cut.
		n := rng.IntN(len(pending) + 1)
		appendTo(t, path, pending[:n], now.Add(-time.Hour+time.Duration(i)*time.Second))
		pending = pending[n:]
		sameRead(t, fmt.Sprintf("append %d", i), &tails, dir)
	}
	if info, _ := os.Stat(path); info.Size() <= 2*tailBytes {
		t.Fatalf("the test file stayed within the tail window (%d bytes)", info.Size())
	}
}

// A file whose size and mtime are unchanged is not opened again.
func TestRolloutTailSkipsUnchangedFile(t *testing.T) {
	dir := t.TempDir()
	path := place(t, dir, "2026/11/08", "rollout-a.jsonl", []byte(tailReport(18, now.Add(-time.Minute), "")+tailModel("gpt-6.1-sol")), now)
	var tails rolloutTails
	first, _ := rolloutReportsFrom(now, rollouts(dir), &tails)
	if !first.Known || first.Model != "gpt-6.1-sol" {
		t.Fatalf("first read %+v", first)
	}
	// An unreadable file can still be stat'ed; only an open would fail.
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	if _, err := os.Open(path); err == nil {
		t.Skip("running as a user that reads any file")
	}
	again, _ := rolloutReportsFrom(now, rollouts(dir), &tails)
	if !reflect.DeepEqual(first, again) {
		t.Fatalf("unchanged file read differently: %+v, then %+v", first, again)
	}
}

// A truncated file and a file replaced under the same name are read from
// their new tail, never merged with what the old content yielded.
func TestRolloutTailTruncationAndRotation(t *testing.T) {
	dir := t.TempDir()
	path := place(t, dir, "2026/11/08", "rollout-a.jsonl",
		[]byte(tailReport(90, now.Add(-2*time.Minute), "bengalfox")+tailReport(40, now.Add(-time.Minute), "")+tailModel("gpt-6.1-sol")), now.Add(-time.Minute))
	var tails rolloutTails
	sameRead(t, "first", &tails, dir)

	// Truncation: shorter content, same file.
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	appendTo(t, path, tailReport(10, now.Add(-30*time.Second), ""), now.Add(-30*time.Second))
	sameRead(t, "truncated", &tails, dir)
	q, logs := rolloutReportsFrom(now, rollouts(dir), &tails)
	if _, found := logs["bengalfox"]; found || q.Model != "" || q.Windows[0].LeftPercent != 90 {
		t.Fatalf("truncated file kept old reports: %+v %+v", q, logs)
	}

	// Rotation: a new file renamed over the old name, longer than before.
	next := filepath.Join(dir, "next.jsonl")
	data := tailModel("gpt-6.2-sol") + strings.Repeat(`{"type":"event_msg"}`+"\n", 50) + tailReport(70, now.Add(-10*time.Second), "")
	if err := os.WriteFile(next, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(next, now.Add(-10*time.Second), now.Add(-10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	sameRead(t, "rotated", &tails, dir)
	if q, _ := rolloutReportsFrom(now, rollouts(dir), &tails); q.Windows[0].LeftPercent != 30 || q.Model != "gpt-6.2-sol" {
		t.Fatalf("rotated file = %+v", q)
	}

	// Rewritten in place to the same size with a new mtime.
	same := strings.Replace(data, `"used_percent":70`, `"used_percent":20`, 1)
	if len(same) != len(data) {
		t.Fatal("rewrite changed the size")
	}
	if err := os.WriteFile(path, []byte(same), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, now.Add(-5*time.Second), now.Add(-5*time.Second)); err != nil {
		t.Fatal(err)
	}
	sameRead(t, "rewritten", &tails, dir)
	if q, _ := rolloutReportsFrom(now, rollouts(dir), &tails); q.Windows[0].LeftPercent != 80 {
		t.Fatalf("rewritten file = %+v", q)
	}
}

// An undated report counts only while its file is recent. The kept tail
// works that out at each read, not when the line was parsed.
func TestRolloutTailUndatedReportAges(t *testing.T) {
	dir := t.TempDir()
	undated := `{"type":"event_msg","payload":{"rate_limits":{"primary":{"used_percent":5,"window_minutes":300,"resets_at":` + fmt.Sprint(now.Add(time.Hour).Unix()) + `}}}}` + "\n"
	place(t, dir, "2026/11/08", "rollout-a.jsonl", []byte(undated), now.Add(-time.Minute))
	var tails rolloutTails
	if q, _ := rolloutReportsFrom(now, rollouts(dir), &tails); !q.Known {
		t.Fatalf("recent undated report = %+v", q)
	}
	later := now.Add(staleAfter + time.Hour)
	q, _ := rolloutReportsFrom(later, rollouts(dir), &tails)
	if want, _ := rolloutReportsFrom(later, rollouts(dir), nil); q.Known || q.Reason != ReasonStale || !reflect.DeepEqual(q, want) {
		t.Fatalf("day-old undated report = %+v, want %+v", q, want)
	}
}

// Files that leave the newest rollouts are forgotten.
func TestRolloutTailForgetsOldFiles(t *testing.T) {
	dir := t.TempDir()
	var tails rolloutTails
	for i := range maxRollouts + 3 {
		place(t, dir, "2026/11/08", fmt.Sprintf("rollout-%02d.jsonl", i), []byte(tailReport(float64(i), now.Add(-time.Hour+time.Duration(i)*time.Minute), "")), now.Add(-time.Hour+time.Duration(i)*time.Minute))
		sameRead(t, fmt.Sprintf("file %d", i), &tails, dir)
	}
	if len(tails.files) != maxRollouts {
		t.Fatalf("%d tails kept, want %d", len(tails.files), maxRollouts)
	}
}

// The watch reuses one read buffer: a repeated read of unchanged files
// allocates no tail buffer.
func TestCodexLimitWatchReusesBuffer(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	saved := codexLimitsDir
	codexLimitsDir = func() (string, error) { return filepath.Join(root, "cache"), nil }
	t.Cleanup(func() { codexLimitsDir = saved })
	clock := time.Now()
	sessions := filepath.Join(root, "sessions")
	place(t, sessions, clock.Format("2006/01/02"), "rollout-a.jsonl",
		[]byte(strings.Repeat(`{"type":"event_msg"}`+"\n", 20000)+tailReport(18, clock.Add(-time.Minute), "")), clock)
	var watch CodexLimitWatch
	first := watch.Read(clock, root)
	if !first.Known {
		t.Fatalf("first read %+v", first)
	}
	capBefore := cap(watch.tails.buf)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	const reads = 20
	for range reads {
		watch.Read(clock, root)
	}
	runtime.ReadMemStats(&after)
	if cap(watch.tails.buf) != capBefore || capBefore == 0 {
		t.Fatalf("read buffer not reused: cap %d then %d", capBefore, cap(watch.tails.buf))
	}
	// A fresh tail read allocates a 256 KB buffer per file; an unchanged
	// read allocates only small bookkeeping.
	if per := (after.TotalAlloc - before.TotalAlloc) / reads; per > 64<<10 {
		t.Fatalf("%d bytes allocated per unchanged read", per)
	}
}

// A log rewritten in place to a larger size is not an append.
func TestRolloutTailRewrittenLarger(t *testing.T) {
	dir := t.TempDir()
	path := place(t, dir, "2026/11/08", "rollout-a.jsonl", []byte(tailReport(18, now.Add(-time.Minute), "")), now.Add(-time.Minute))
	var tails rolloutTails
	sameRead(t, "first", &tails, dir)
	text := tailModel("gpt-6.1-sol") + tailReport(40, now.Add(-2*time.Minute), "") + tailModel("gpt-6.2-sol")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	sameRead(t, "rewritten", &tails, dir)
}

func TestOldClaudeTurnRatesAreRemoved(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old, path := filepath.Join(dir, "claude-turn-rates.json"), filepath.Join(dir, "claude-rate-limits.json")
	if err := os.WriteFile(old, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	recordClaudeRateLimitAt([]byte(`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.5,"resetsAt":1}}}}`), now, path)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old file is still there: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
