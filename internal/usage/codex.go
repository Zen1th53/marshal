package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// tailBytes is how much of the end of a rollout file is read.
	tailBytes = 256 << 10
	// staleAfter is how old a report may be before it is no longer trusted.
	staleAfter = 24 * time.Hour
	// dayFolders is how many newest non-empty day folders are searched for
	// the newest rollout, so a session begun the day before still counts.
	dayFolders = 2
)

// Reasons a Codex reading is unknown.
const (
	ReasonNoFile      = "no file"
	ReasonStale       = "stale"
	ReasonNotReported = "not reported"
	ReasonMalformed   = "malformed"
	ReasonReset       = "reset since last report"
	ReasonOutOfRange  = "out of range"
	ReasonMissing     = "missing field"
)

// readCodex reads the newest rate-limit report in the tails of recent
// rollouts under dir (dir/YYYY/MM/DD/rollout-*.jsonl).
func readCodex(now time.Time, dir string) Quota {
	q := Quota{Provider: "codex", From: "codex session log", ReadAt: now, Reason: ReasonNoFile}
	var best, undated Quota
	var bestPath, undatedPath string
	for _, f := range rollouts(dir) {
		report, valid, err := readCodexRollout(now, f)
		if err != nil {
			continue
		}
		if valid {
			if report.AsOf.IsZero() {
				if undatedPath == "" {
					undated, undatedPath = report, f.path
				}
			} else if bestPath == "" || report.AsOf.After(best.AsOf) {
				best, bestPath = report, f.path
			}
		} else if q.Reason == ReasonNoFile || q.Reason == ReasonNotReported {
			q.Reason, q.Windows = report.Reason, report.Windows
		}
	}
	if bestPath == "" {
		best, bestPath = undated, undatedPath
	}
	if bestPath == "" {
		return q
	}
	q.Windows, q.Known, q.Reason, q.AsOf, q.Stale = best.Windows, best.Known, best.Reason, best.AsOf, best.Stale
	q.Plan, q.PlanAsOf = best.Plan, best.PlanAsOf
	if q.Known {
		q.Model = lastModel(bestPath)
	}
	return q
}

func readCodexRollout(now time.Time, file rolloutFile) (Quota, bool, error) {
	diagnostic := Quota{Reason: ReasonNotReported}
	var dated, undated Quota
	_, err := lastLineWith(file.path, `"rate_limits"`, func(line []byte) bool {
		report, valid := codexLogReport(now, line)
		switch {
		case !valid:
			if diagnostic.Reason == ReasonNotReported {
				diagnostic = report
			}
		case report.AsOf.IsZero():
			if undated.Reason == "" && !undated.Known {
				undated = report
			}
		case report.AsOf.After(dated.AsOf):
			dated = report
		}
		return false // A prior line may carry the newest timestamp.
	})
	if !dated.AsOf.IsZero() {
		if now.Sub(dated.AsOf) >= staleAfter {
			// Too old for its figures, but the plan it names stays dated.
			dated = Quota{Reason: ReasonStale, AsOf: dated.AsOf, Plan: dated.Plan, PlanAsOf: dated.PlanAsOf}
		}
		return dated, true, err
	}
	if undated.Known || undated.Reason != "" {
		// Older records with no timestamp can be displayed as old with an
		// unknown observation time. File age only bounds this legacy case.
		if age := now.Sub(file.mod); age < 0 || age >= staleAfter {
			return Quota{Reason: ReasonStale}, false, err
		}
		return undated, true, err
	}
	return diagnostic, false, err
}

// A structurally valid report can supersede older figures even after it resets.
// Null or malformed data cannot.
func codexLogReport(now time.Time, line []byte) (Quota, bool) {
	limits, asOf, reason := decodeRateLimits(line)
	q := Quota{AsOf: asOf, Reason: reason}
	if reason != "" {
		return q, false
	}
	if plan, _ := limits["plan_type"].(string); strings.TrimSpace(plan) != "" {
		// The raw plan; ReadCodexLimits makes it a label.
		q.Plan, q.PlanAsOf = strings.TrimSpace(plan), asOf
	}
	if id, _ := limits["limit_id"].(string); id != "" && id != "codex" {
		// A model with its own bucket (Codex-Spark): not Codex's main limit.
		q.Reason = ReasonNotReported
		return q, false
	}
	firstReason := ""
	valid := false
	for _, key := range []string{"primary", "secondary"} {
		raw, present := limits[key]
		if !present || raw == nil {
			continue
		}
		win, why := codexWindow(now, key, raw)
		q.Windows = append(q.Windows, win)
		valid = valid || why == "" || why == ReasonReset
		if win.Known() {
			q.Known = true
		} else if firstReason == "" {
			firstReason = why
		}
	}
	switch {
	case len(q.Windows) == 0:
		q.Reason = ReasonNotReported
	case !q.Known:
		q.Reason = firstReason
	}
	q.Stale = q.Known && (asOf.IsZero() || now.Sub(asOf) >= FreshFor)
	return q, valid
}

// lastModel is the model of the newest turn_context in the tail of the
// rollout at path, or "" when the tail names none. Only that one field is
// decoded, and only a plain model id is kept.
func lastModel(path string) string {
	line, err := lastLineWith(path, `"turn_context"`, nil)
	if err != nil || line == nil {
		return ""
	}
	var rec struct {
		Type    string `json:"type"`
		Payload struct {
			Model string `json:"model"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Type != "turn_context" {
		return ""
	}
	m := rec.Payload.Model
	if len(m) == 0 || len(m) > 64 {
		return ""
	}
	for _, c := range m {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return m
}

// codexWindow turns one rate_limits entry into a Window, unknown with a
// reason unless every field is present and in range.
func codexWindow(now time.Time, key string, raw any) (Window, string) {
	win := Window{Label: key}
	obj, ok := raw.(map[string]any)
	if !ok {
		return win, ReasonMalformed
	}
	if m, present := obj["window_minutes"]; present {
		n, ok := m.(json.Number)
		if !ok {
			return win, ReasonMalformed
		}
		minutes, err := n.Int64()
		if err != nil || minutes <= 0 || minutes > maxWindowMinutes {
			return win, ReasonMalformed
		}
		win.Label = windowLabel(minutes)
		win.Duration = time.Duration(minutes) * time.Minute
	} else {
		return win, ReasonMissing
	}
	used, ok, why := number(obj, "used_percent")
	if !ok {
		return win, why
	}
	if used < 0 || used > 100 {
		return win, ReasonOutOfRange
	}
	r, present := obj["resets_at"]
	if !present || r == nil {
		return win, ReasonMissing
	}
	n, isNum := r.(json.Number)
	if !isNum {
		return win, ReasonMalformed
	}
	secs, err := n.Int64()
	if err != nil || secs <= 0 {
		return win, ReasonMalformed
	}
	resets := time.Unix(secs, 0)
	if !resets.After(now) {
		return win, ReasonReset
	}
	win.LeftPercent, win.ResetsAt = 100-used, resets
	return win, ""
}

func number(obj map[string]any, key string) (float64, bool, string) {
	v, present := obj[key]
	if !present || v == nil {
		return 0, false, ReasonMissing
	}
	n, ok := v.(json.Number)
	if !ok {
		return 0, false, ReasonMalformed
	}
	f, err := n.Float64()
	if err != nil {
		return 0, false, ReasonMalformed
	}
	return f, true, ""
}

// windowLabel names a window by its length: 5h, wk or <n>m.
func windowLabel(minutes int64) string {
	switch minutes {
	case 300:
		return "5h"
	case 10080:
		return "wk"
	}
	return strconv.FormatInt(minutes, 10) + "m"
}

// decodeRateLimits decodes one JSONL line strictly and finds its
// rate_limits object and event timestamp.
func decodeRateLimits(line []byte) (map[string]any, time.Time, string) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return nil, time.Time{}, ReasonMalformed
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, time.Time{}, ReasonMalformed
	}
	raw, found := findKey(v, "rate_limits")
	if !found {
		return nil, time.Time{}, ReasonMalformed
	}
	if raw == nil {
		return nil, time.Time{}, ReasonNotReported
	}
	limits, ok := raw.(map[string]any)
	if !ok {
		return nil, time.Time{}, ReasonMalformed
	}
	var at time.Time
	if timestamp, exists := v["timestamp"]; exists {
		value, ok := timestamp.(string)
		if !ok {
			return nil, time.Time{}, ReasonMalformed
		}
		var err error
		at, err = time.Parse(time.RFC3339Nano, value)
		if err != nil || at.IsZero() {
			return nil, time.Time{}, ReasonMalformed
		}
	}
	return limits, at, ""
}

// findKey is the first value under key, depth first, in object key order.
func findKey(v any, key string) (any, bool) {
	switch t := v.(type) {
	case map[string]any:
		if val, ok := t[key]; ok {
			return val, true
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if val, ok := findKey(t[k], key); ok {
				return val, true
			}
		}
	case []any:
		for _, e := range t {
			if val, ok := findKey(e, key); ok {
				return val, true
			}
		}
	}
	return nil, false
}

// lastLineWith is the last complete line in the tail of path that contains
// marker and passes accept (if set), or nil when none does.
func lastLineWith(path, marker string, accept func([]byte) bool) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	off := int64(0)
	if info.Size() > tailBytes {
		off = info.Size() - tailBytes
	}
	buf := make([]byte, info.Size()-off)
	n, err := f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	buf = buf[:n]
	if off > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return nil, nil
		}
		buf = buf[i+1:]
	}
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		return nil, nil
	}
	buf = buf[:end]
	for len(buf) > 0 {
		start := bytes.LastIndexByte(buf, '\n') + 1
		line := buf[start:]
		if bytes.Contains(line, []byte(marker)) {
			line = bytes.TrimRight(line, "\r")
			if accept == nil || accept(line) {
				return line, nil
			}
		}
		if start == 0 {
			break
		}
		buf = buf[:start-1]
	}
	return nil, nil
}

// rolloutFile is one rollout file and its modification time.
type rolloutFile struct {
	path string
	mod  time.Time
}

// maxRollouts is how many of the newest rollouts are searched for a report.
const maxRollouts = 8

// rollouts is the rollout-*.jsonl files in the newest dayFolders non-empty
// day folders under dir, most recently modified first, at most maxRollouts.
func rollouts(dir string) []rolloutFile {
	if dir == "" {
		return nil
	}
	var out []rolloutFile
	seen := 0
	collect := func() []rolloutFile {
		sort.SliceStable(out, func(i, j int) bool {
			if !out[i].mod.Equal(out[j].mod) {
				return out[i].mod.After(out[j].mod)
			}
			return filepath.Base(out[i].path) > filepath.Base(out[j].path)
		})
		return out[:min(len(out), maxRollouts)]
	}
	for _, year := range datedDirs(dir, 4) {
		for _, month := range datedDirs(year, 2) {
			for _, day := range datedDirs(month, 2) {
				files := rolloutsIn(day)
				if len(files) == 0 {
					continue
				}
				out = append(out, files...)
				if seen++; seen >= dayFolders {
					return collect()
				}
			}
		}
	}
	return collect()
}

// datedDirs is dir's subdirectories named by width digits, newest first.
func datedDirs(dir string, width int) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && len(e.Name()) == width && allDigits(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = filepath.Join(dir, n)
	}
	return out
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// rolloutsIn is the regular rollout-*.jsonl files in dir.
func rolloutsIn(dir string) []rolloutFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []rolloutFile
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, rolloutFile{filepath.Join(dir, name), info.ModTime()})
	}
	return out
}

// String is the quota for logs and tests.
func (q Quota) String() string {
	if !q.Known {
		return q.Provider + " unknown (" + q.Reason + ")"
	}
	parts := make([]string, len(q.Windows))
	for i, w := range q.Windows {
		if w.Known() {
			parts[i] = fmt.Sprintf("%s %s%%", w.Label, w.LeftShown())
		} else {
			parts[i] = w.Label + " unknown"
		}
	}
	return q.Provider + " " + strings.Join(parts, " ") + " left"
}
