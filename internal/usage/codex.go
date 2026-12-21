package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// tailBytes is how much of the end of a rollout file is read.
	tailBytes = 256 << 10
	// staleAfter bounds legacy undated Codex reports and Claude cache reads.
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
	q, _ := readCodexReports(now, dir)
	for i, w := range q.Windows {
		q.Windows[i] = w.At(now)
	}
	return q
}

func readCodexReports(now time.Time, dir string) (Quota, map[string]Quota) {
	return rolloutReports(now, rollouts(dir))
}

func rolloutReports(now time.Time, files []rolloutFile) (Quota, map[string]Quota) {
	return rolloutReportsFrom(now, files, nil)
}

// rolloutReportsFrom is rolloutReports reading through tails, which keeps
// what each file yielded so that only appended bytes are parsed. With nil
// tails every file's tail is read afresh.
func rolloutReportsFrom(now time.Time, files []rolloutFile, tails *rolloutTails) (Quota, map[string]Quota) {
	q := Quota{Provider: "codex", From: "codex session log", ReadAt: now, Reason: ReasonNoFile}
	reports := make(map[string]Quota)
	var main *rolloutTail
	buf := tails.buffer()
	for _, f := range files {
		t := tails.tail(f.path)
		if err := t.update(f.path, buf); err != nil {
			continue
		}
		fileReports, diagnostic := t.reports(now, f.mod)
		for id, report := range fileReports {
			current, found := reports[id]
			if id == "" && (!found || report.AsOf.After(current.AsOf)) {
				main = t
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
		if q.Known && main != nil && main.hasModel {
			q.Model = main.model
		}
	}
	tails.keep(files)
	return q, reports
}

// A structurally valid report can supersede older figures even after it resets.
func codexLogReport(line []byte) (string, Quota, bool) {
	limits, asOf, reason := decodeRateLimits(line)
	q := Quota{AsOf: asOf, Reason: reason, From: "codex session log"}
	if reason != "" {
		return "", q, false
	}
	if plan, _ := limits["plan_type"].(string); strings.TrimSpace(plan) != "" {
		// The raw plan; ReadCodexLimits makes it a label.
		q.Plan, q.PlanAsOf = strings.TrimSpace(plan), asOf
	}
	id, _ := limits["limit_id"].(string)
	if id == "codex" {
		id = ""
	}
	model, _ := limits["normal_model_slug"].(string)
	firstReason := ""
	valid := false
	for _, key := range []string{"primary", "secondary"} {
		raw, present := limits[key]
		if !present || raw == nil {
			continue
		}
		win, why := codexWindow(key, raw)
		win.ObservedAt, win.From = asOf, q.From
		if id != "" {
			win = codexNamedWindow(win, id, model)
		}
		q.Windows = append(q.Windows, win)
		valid = valid || win.Known()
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
	if id != "" && len(q.Windows) > 0 {
		id = q.Windows[0].LimitID
	}
	return id, q, valid
}

// mergeCodexReports combines two reports of the same bucket. Compare each
// window with its own counterpart and keep its original source and date.
func mergeCodexReports(current, incoming Quota) Quota {
	if len(current.Windows) == 0 {
		return incoming
	}
	windows := slices.Clone(current.Windows)
	for _, w := range incoming.Windows {
		key := codexWindowKey(w)
		i := slices.IndexFunc(windows, func(existing Window) bool { return codexWindowKey(existing) == key })
		if i < 0 {
			windows = append(windows, w)
		} else {
			windows[i] = newerCodexWindow(windows[i], w)
		}
	}
	// Older session schemas omit the model associated with a named bucket.
	for _, report := range []Quota{incoming, current} {
		if i := slices.IndexFunc(report.Windows, func(w Window) bool { return w.LimitModel != "" }); i >= 0 {
			for j := range windows {
				if windows[j].LimitModel == "" {
					windows[j].LimitModel = report.Windows[i].LimitModel
				}
			}
			break
		}
	}
	if incoming.AsOf.After(current.AsOf) {
		current = incoming
	}
	current.Windows = windows
	return current
}

func codexWindowKey(w Window) string {
	if w.Duration > 0 {
		return KindName(windowLabel(int64(w.Duration / time.Minute)))
	}
	_, kind := SplitLabel(w.Label)
	return KindName(kind)
}

func newerCodexWindow(current, incoming Window) Window {
	if !current.Known() {
		return incoming
	}
	if !incoming.Known() {
		return current
	}
	older, newer := current, incoming
	if !incoming.ObservedAt.After(current.ObservedAt) {
		older, newer = incoming, current
	}
	// A reset from an earlier period, or a default full window with no use
	// yet, does not end an already reported period that still had time left
	// when the newer reading was taken.
	if !newer.ObservedAt.IsZero() && older.LeftPercent < 100 && older.ResetsAt.After(newer.ObservedAt) &&
		(Quota{}).WindowNotStarted(newer, newer.ObservedAt) {
		return older
	}
	return newer
}

func codexWindowsStale(windows []Window, now time.Time) bool {
	return Quota{Windows: windows}.CodexStaleAt(now)
}

// CodexStaleAt rechecks a retained reading between polls. Separately
// observed windows can be older than the report's latest timestamp.
func (q Quota) CodexStaleAt(now time.Time) bool {
	if q.Stale {
		return true
	}
	windows := q.Windows
	// A stale, expired 5h observation cannot make a live weekly figure old.
	hasLive := slices.ContainsFunc(windows, func(w Window) bool { return w.Known() && !w.ResetPassed(now) })
	return slices.ContainsFunc(windows, func(w Window) bool {
		at := w.ObservedAt
		if at.IsZero() {
			at = q.AsOf
		}
		return w.Known() && (!hasLive || !w.ResetPassed(now)) &&
			(at.IsZero() || now.Sub(at) >= FreshFor)
	})
}

// lastModel is the model of the newest turn_context in the tail of the
// rollout at path, or "" when the tail names none. Only that one field is
// decoded, and only a plain model id is kept.
func lastModel(path string) string {
	line, err := lastLineWith(path, `"turn_context"`, nil)
	if err != nil || line == nil {
		return ""
	}
	return rolloutModel(line)
}

// rolloutModel is the plain model id a turn_context line names, or "".
func rolloutModel(line []byte) string {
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
	if !safeCodexIdentifier(m) {
		return ""
	}
	return m
}

// codexWindow turns one rate_limits entry into a Window, unknown with a
// reason unless every field is present and in range.
func codexWindow(key string, raw any) (Window, string) {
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
	win.LeftPercent, win.ResetsAt = 100-used, time.Unix(secs, 0)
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

// windowLabel names a window by its length in plain units: 5h, wk, 30d,
// never a long count of minutes.
func windowLabel(minutes int64) string {
	switch {
	case minutes == 10080:
		return "wk"
	case minutes >= 1440 && minutes%1440 == 0:
		return strconv.FormatInt(minutes/1440, 10) + "d"
	case minutes >= 60 && minutes%60 == 0:
		return strconv.FormatInt(minutes/60, 10) + "h"
	}
	return strconv.FormatInt(minutes, 10) + "m"
}

// HumaneWindow rewrites a window label printed in minutes ("43200m", as an
// older report stored it) into days or hours; any other label is unchanged.
func HumaneWindow(label string) string {
	n, ok := strings.CutSuffix(label, "m")
	if !ok {
		return label
	}
	minutes, err := strconv.ParseInt(n, 10, 64)
	if err != nil || minutes <= 0 {
		return label
	}
	return windowLabel(minutes)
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
