package usage

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// now is between the fixtures' last report and their resets: the 5h
// window resets at 19:08:49 UTC and the weekly one on 14 Nov.
var now = time.Date(2026, 11, 8, 18, 0, 0, 0, time.UTC)

// place writes data as dir/YYYY/MM/DD/name with modification time mod.
func place(t *testing.T, dir, day, name string, data []byte, mod time.Time) string {
	t.Helper()
	folder := filepath.Join(dir, filepath.FromSlash(day))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
	return path
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func codexFrom(t *testing.T, name string, mod time.Time) Quota {
	t.Helper()
	dir := t.TempDir()
	place(t, dir, "2026/11/08", "rollout-2026-11-08T17-00-00-s1.jsonl", fixture(t, name), mod)
	return readCodex(now, dir)
}

func TestCodexFresh(t *testing.T) {
	q := codexFrom(t, "fresh.jsonl", now.Add(-time.Minute))
	if !q.Known || q.Reason != "" || len(q.Windows) != 2 {
		t.Fatalf("fresh = %+v", q)
	}
	if want := now.Add(-40 * time.Minute); !q.AsOf.Equal(want) || q.From != "codex session log" || !q.ReadAt.Equal(now) {
		t.Fatalf("fresh metadata = %+v, want event time %v", q, want)
	}
	// The last complete report wins: not the earlier 5/40, and not the
	// unterminated 99 line still being written.
	want := []Window{
		{Label: "5h", LeftPercent: 82, ResetsAt: time.Unix(1794164929, 0), Duration: 5 * time.Hour},
		{Label: "wk", LeftPercent: 49, ResetsAt: time.Unix(1794665063, 0), Duration: 7 * 24 * time.Hour},
	}
	for i, w := range want {
		got := q.Windows[i]
		if got.Label != w.Label || got.LeftPercent != w.LeftPercent || !got.ResetsAt.Equal(w.ResetsAt) || got.Duration != w.Duration || !got.Known() {
			t.Fatalf("window %d = %+v, want %+v", i, got, w)
		}
	}
	if s := q.String(); s != "codex 5h 82% wk 49% left" {
		t.Fatalf("String = %q", s)
	}
}

func TestCodexUnknown(t *testing.T) {
	t.Run("reset passed", func(t *testing.T) {
		q := codexFrom(t, "reset-passed.jsonl", now.Add(-time.Minute))
		if !q.Known || len(q.Windows) != 2 || !resetWindow(q.Windows[0], time.Unix(1794150000, 0)) || !resetWindow(q.Windows[1], time.Unix(1794155000, 0)) {
			t.Fatalf("reset windows: %+v", q.Windows)
		}
	})
	for _, tc := range []struct {
		name, file string
		mod        time.Time
		reason     string
	}{
		{"out of range", "out-of-range.jsonl", now.Add(-time.Minute), ReasonOutOfRange},
		{"missing field", "missing-field.jsonl", now.Add(-time.Minute), ReasonMissing},
		{"trailing data", "trailing.jsonl", now.Add(-time.Minute), ReasonMalformed},
		{"null limits", "null-limits.jsonl", now.Add(-time.Minute), ReasonNotReported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := codexFrom(t, tc.file, tc.mod)
			if q.Known || q.Reason != tc.reason {
				t.Fatalf("got %+v, want unknown (%s)", q, tc.reason)
			}
			for _, w := range q.Windows {
				if w.Known() || w.LeftPercent != 0 {
					t.Fatalf("unknown provider has a percent: %+v", w)
				}
			}
		})
	}
}

func TestCodexPartialWindow(t *testing.T) {
	q := codexFrom(t, "reset-partial.jsonl", now.Add(-time.Minute))
	if !q.Known || len(q.Windows) != 2 {
		t.Fatalf("partial = %+v", q)
	}
	if q.Windows[0].Label != "5h" || !resetWindow(q.Windows[0], time.Unix(1794150000, 0)) {
		t.Fatalf("reset 5h window must show 100%%: %+v", q.Windows[0])
	}
	if !q.Windows[1].Known() || q.Windows[1].LeftPercent != 49 {
		t.Fatalf("weekly = %+v", q.Windows[1])
	}
}

func TestCodexNoFile(t *testing.T) {
	for name, dir := range map[string]string{"empty dir": t.TempDir(), "missing dir": filepath.Join(t.TempDir(), "nope"), "no dir": ""} {
		if q := readCodex(now, dir); q.Known || q.Reason != ReasonNoFile {
			t.Fatalf("%s: %+v", name, q)
		}
	}
	// Files that are not rollouts, or not in a dated folder, do not count.
	dir := t.TempDir()
	place(t, dir, "2026/11/08", "history.jsonl", fixture(t, "fresh.jsonl"), now)
	place(t, dir, "latest/11/08", "rollout-x.jsonl", fixture(t, "fresh.jsonl"), now)
	if q := readCodex(now, dir); q.Known || q.Reason != ReasonNoFile {
		t.Fatalf("non-rollouts: %+v", q)
	}
	// A rollout with no rate_limits yet is not reported.
	place(t, dir, "2026/11/08", "rollout-a.jsonl", []byte("{\"type\":\"session_meta\"}\n"), now)
	if q := readCodex(now, dir); q.Known || q.Reason != ReasonNotReported {
		t.Fatalf("no report: %+v", q)
	}
}

func TestCodexNewestRollout(t *testing.T) {
	dir := t.TempDir()
	fresh, stale := fixture(t, "fresh.jsonl"), fixture(t, "reset-passed.jsonl")
	// An older day, and an older file in the newest day, lose to the
	// newest file of the newest day.
	place(t, dir, "2026/10/31", "rollout-old.jsonl", stale, now.Add(-time.Hour))
	place(t, dir, "2026/11/08", "rollout-b.jsonl", stale, now.Add(-30*time.Minute))
	place(t, dir, "2026/11/08", "rollout-c.jsonl", fresh, now.Add(-time.Minute))
	if q := readCodex(now, dir); !q.Known {
		t.Fatalf("newest = %+v", q)
	}
	// A session begun yesterday and still writing beats today's older one.
	dir = t.TempDir()
	place(t, dir, "2026/11/08", "rollout-today.jsonl", stale, now.Add(-30*time.Minute))
	place(t, dir, "2026/11/07", "rollout-yesterday.jsonl", fresh, now.Add(-time.Minute))
	if q := readCodex(now, dir); !q.Known {
		t.Fatalf("still-running session = %+v", q)
	}
	// Folders are ordered by date, not by modification time.
	dir = t.TempDir()
	place(t, dir, "2025/12/31", "rollout-y.jsonl", fresh, now.Add(-time.Minute))
	place(t, dir, "2026/01/01", "rollout-a.jsonl", stale, now.Add(-time.Minute))
	place(t, dir, "2026/01/02", "rollout-b.jsonl", stale, now.Add(-2*time.Minute))
	if q := readCodex(now, dir); !q.Known || q.String() != "codex 5h 100% wk 100% left" {
		t.Fatalf("dated order = %+v", q)
	}
}

func TestCodexCutLine(t *testing.T) {
	report := func(used string) string {
		return `{"timestamp":"2026-11-08T18:00:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":` + used + `,"window_minutes":300,"resets_at":1794164929}}}}` + "\n"
	}
	pad := strings.Repeat("x", tailBytes)
	// The huge line mentions rate_limits and is valid JSON, but the tail
	// window cuts it, so the report after it is the one read.
	var b bytes.Buffer
	b.WriteString(report("1.0"))
	b.WriteString(`{"rate_limits":{"primary":{"used_percent":2.0,"window_minutes":300,"resets_at":1794164929}},"pad":"` + pad + `"}` + "\n")
	b.WriteString(report("18.0"))
	dir := t.TempDir()
	path := place(t, dir, "2026/11/08", "rollout-a.jsonl", b.Bytes(), now)
	q := readCodex(now, dir)
	if !q.Known || q.Windows[0].LeftPercent != 82 {
		t.Fatalf("after cut line = %+v", q)
	}
	// Alone, the cut line is skipped and nothing is reported; it is never
	// decoded from its remains.
	cut := `{"pad":"` + pad + `","rate_limits":{"primary":{"used_percent":2.0,"window_minutes":300,"resets_at":1794164929}}}` + "\n"
	if err := os.WriteFile(path, []byte(report("1.0")+cut), 0o644); err != nil {
		t.Fatal(err)
	}
	if q := readCodex(now, dir); q.Known || q.Reason != ReasonNotReported {
		t.Fatalf("cut line alone = %+v", q)
	}
	// A file within the tail window keeps its first line.
	if err := os.WriteFile(path, []byte(report("18.0")), 0o644); err != nil {
		t.Fatal(err)
	}
	if q := readCodex(now, dir); !q.Known {
		t.Fatalf("short file = %+v", q)
	}
}

func TestCodexStaleMark(t *testing.T) {
	for _, age := range []time.Duration{time.Minute, 30 * time.Minute, 24 * time.Hour} {
		dir := t.TempDir()
		at := now.Add(-age)
		data := bytes.ReplaceAll(fixture(t, "fresh.jsonl"), []byte("2026-11-08T17:20:00.000Z"), []byte(at.Format(time.RFC3339Nano)))
		// Use a single recorded event so its date determines freshness.
		line := bytes.Split(data, []byte("\n"))[2]
		place(t, dir, "2026/11/08", "rollout-a.jsonl", append(line, '\n'), now)
		q := readCodex(now, dir)
		if !q.AsOf.Equal(at) || !q.Known || q.Stale != (age >= FreshFor) || q.Reason != "" {
			t.Errorf("report age %v, mtime now: %+v", age, q)
		}
		if age < FreshFor && (q.CodexStaleAt(at.Add(FreshFor-time.Second)) || !q.CodexStaleAt(at.Add(FreshFor))) {
			t.Errorf("cached reading did not age at FreshFor: %+v", q)
		}
	}
}

func TestCodexUndatedLegacyReportDoesNotClaimFreshness(t *testing.T) {
	dir := t.TempDir()
	line := `{"type":"event_msg","payload":{"rate_limits":{"primary":{"used_percent":18,"window_minutes":300,"resets_at":1794164929}}}}` + "\n"
	path := place(t, dir, "2026/11/08", "rollout-a.jsonl", []byte(line), now.Add(-time.Minute))
	q := ReadCodex(now, dir)
	if !q.Known || !q.Stale || !q.AsOf.IsZero() {
		t.Fatalf("undated report = %+v", q)
	}
	old := now.Add(-24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if q := ReadCodex(now, dir); q.Known || q.Reason != ReasonStale {
		t.Fatalf("old undated report = %+v", q)
	}
}

func TestCodexInvalidLaterRecordsAndUnrelatedAppends(t *testing.T) {
	dir := t.TempDir()
	good := fixture(t, "fresh.jsonl")
	good = good[:bytes.LastIndexByte(good, '\n')+1]
	data := append(good, []byte(
		`{"timestamp":"2026-11-08T17:35:00Z","payload":{"rate_limits":null}}`+"\n"+
			`{"timestamp":"2026-11-08T17:36:00Z","payload":{"rate_limits":{"primary":{"used_percent":"40"}}}}`+"\n"+
			`{"timestamp":"2026-11-08T17:37:00Z","payload":{"rate_limits":`+"\n"+
			`{"timestamp":"invalid","payload":{"rate_limits":{"primary":{"used_percent":99,"window_minutes":300,"resets_at":1794164929}}}}`+"\n")...)
	place(t, dir, "2026/11/08", "rollout-a.jsonl", data, now.Add(-time.Minute))
	older := bytes.ReplaceAll(good, []byte("2026-11-08T17:20:00.000Z"), []byte("2026-11-08T17:15:00.000Z"))
	place(t, dir, "2026/11/08", "rollout-b.jsonl", older, now)
	place(t, dir, "2026/11/08", "rollout-c.jsonl", fixture(t, "null-limits.jsonl"), now)
	q := readCodex(now, dir)
	if !q.Known || !q.Stale || !q.AsOf.Equal(now.Add(-40*time.Minute)) || q.Windows[0].LeftPercent != 82 {
		t.Fatalf("fallback report = %+v", q)
	}
}

func TestCodexWindowLabels(t *testing.T) {
	for minutes, want := range map[int64]string{300: "5h", 10080: "wk", 60: "1h", 90: "90m", 1440: "1d", 43200: "30d"} {
		if got := windowLabel(minutes); got != want {
			t.Errorf("windowLabel(%d) = %q, want %q", minutes, got, want)
		}
	}
	q := codexFrom(t, "other-window.jsonl", now.Add(-time.Minute))
	if !q.Known || len(q.Windows) != 1 || q.Windows[0].Label != "1h" {
		t.Fatalf("other window = %+v", q)
	}
}

// A Codex chat that just started has written no report yet: its rollout is
// the newest but holds no rate_limits line. The last report Codex wrote, in
// the session before, is the reading, so a limit just shown does not turn to
// "unknown" when the chat opens.
func TestCodexNewSessionKeepsTheLastReport(t *testing.T) {
	dir := t.TempDir()
	place(t, dir, "2026/11/08", "rollout-earlier.jsonl", fixture(t, "fresh.jsonl"), now.Add(-10*time.Minute))
	place(t, dir, "2026/11/08", "rollout-new.jsonl", []byte("{\"type\":\"session_meta\"}\n"), now.Add(-time.Second))
	q := readCodex(now, dir)
	if !q.Known || q.Windows[0].LeftPercent != 82 || !q.AsOf.Equal(now.Add(-40*time.Minute)) {
		t.Fatalf("new session = %+v", q)
	}
	// A later file with reset windows does not displace active readings.
	place(t, dir, "2026/11/08", "rollout-newer.jsonl", fixture(t, "reset-passed.jsonl"), now)
	if q := readCodex(now, dir); !q.Known || q.String() != "codex 5h 82% wk 49% left" {
		t.Fatalf("newer reset report = %+v", q)
	}
}

// TestCodexModel reads the newest turn_context's model from the same rollout
// the figures came from; a rollout naming none, or a model that is not a plain
// id, leaves Model empty.
func TestCodexModel(t *testing.T) {
	if q := codexFrom(t, "model.jsonl", now.Add(-time.Minute)); !q.Known || q.Model != "gpt-6.1-sol" {
		t.Fatalf("model = %q (%+v)", q.Model, q)
	}
	if q := codexFrom(t, "fresh.jsonl", now.Add(-time.Minute)); q.Model != "" {
		t.Fatalf("no turn_context: model = %q", q.Model)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "r.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"turn_context","payload":{"model":"gpt 6; rm"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if m := lastModel(path); m != "" {
		t.Fatalf("unsafe model kept: %q", m)
	}
}

// A session that ran a model with its own Codex bucket logs that bucket's
// figures; they are not the provider's main limit.
func TestCodexSessionLogSkipsOtherBuckets(t *testing.T) {
	dir := t.TempDir()
	reset := now.Add(time.Hour).Unix()
	main := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":20,"window_minutes":300,"resets_at":%d}}}}`,
		now.Add(-2*time.Minute).Format(time.RFC3339Nano), reset)
	spark := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex_bengalfox","primary":{"used_percent":100,"window_minutes":300,"resets_at":%d}}}}`,
		now.Add(-time.Minute).Format(time.RFC3339Nano), reset)
	place(t, dir, "2026/11/08", "rollout-a.jsonl", []byte(main+"\n"+spark+"\n"), now)
	q := readCodex(now, dir)
	if win, ok := q.Binding(); !ok || win.LeftPercent != 80 {
		t.Fatalf("session log binding = %+v %v (%+v), want the main bucket's 80%%", win, ok, q)
	}
}

func TestHumaneWindowAndKindName(t *testing.T) {
	for in, want := range map[string]string{"43200m": "30d", "300m": "5h", "90m": "90m", "5h": "5h", "wk": "wk", "month": "month", "m": "m", "0m": "0m"} {
		if got := HumaneWindow(in); got != want {
			t.Errorf("HumaneWindow(%q) = %q, want %q", in, got, want)
		}
	}
	if KindName("43200m") != "30d" || KindName("wk") != "weekly" {
		t.Errorf("KindName must name windows humanely")
	}
}
