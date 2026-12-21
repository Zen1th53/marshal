package usage

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// ModelGroup is one family of models agy offers.
type ModelGroup struct {
	Name    string
	Offered bool
}

// Each agy CLI read starts two processes of about 190 MB, so they are rare.
const (
	// AgyQuotaEvery is the minimum interval between agy CLI quota reads.
	AgyQuotaEvery = 12 * time.Minute
	// AgyAfterUseEvery is how soon after the last read an agy worker that
	// finished (NoteAgyUsed) allows the next one: its use changed the
	// figures.
	AgyAfterUseEvery = 2 * time.Minute
	// agyHoldAtMost bounds the wait for a spent window's reset, against a
	// reset time agy reports wrongly.
	agyHoldAtMost = 8 * 24 * time.Hour
)

// Serialize catalog refreshes without locking out readers of the last offer.
var agyOfferRead sync.Mutex

var agyOffer struct {
	sync.Mutex
	at     time.Time
	groups []string
	models []string
	err    bool
}

// agyUsageLister runs `agy -p /usage`, which prints one tab-separated record
// per quota window: group, window, percent left, reset time (UTC when not
// printed to a terminal). Tests replace it.
var agyUsageLister = func(ctx context.Context) ([]byte, error) {
	path, err := exec.LookPath("agy")
	if err != nil {
		return nil, err
	}
	// Both streams: a signed-out agy asks for authentication on either and
	// then waits until the bound; what it printed is still returned.
	return workerlaunch.ReadProvider(ctx, nil, true, path, "-p", "/usage")
}

// parseAgyUsage reads agy's /usage records into windows labelled by group
// and window ("Gemini 5h", "Claude and GPT wk", "Gemini 4 Argon wk").
func parseAgyUsage(out []byte, now time.Time) []Window {
	var windows []Window
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 3 || len(f) > 4 {
			continue
		}
		group := strings.TrimSuffix(strings.TrimSpace(f[0]), " Models")
		group = strings.TrimSuffix(group, " models")
		switch {
		case strings.EqualFold(group, "Gemini"):
			group = "Gemini"
		case strings.EqualFold(group, "Claude and GPT"):
			group = "Claude and GPT"
		}
		label := agyWindowLabel(group, strings.TrimSpace(f[1]))
		value := strings.TrimSpace(f[2])
		if strings.EqualFold(value, "disabled") {
			windows = append(windows, Window{Label: label, Disabled: true})
			continue
		}
		if len(f) != 4 {
			continue
		}
		pct, err := strconv.ParseFloat(strings.TrimSuffix(value, "%"), 64)
		if err != nil || math.IsNaN(pct) || pct < 0 || pct > 100 {
			continue
		}
		resets, err := time.Parse(time.RFC3339, strings.TrimSpace(f[3]))
		if err != nil {
			continue
		}
		windows = append(windows, Window{Label: label, LeftPercent: pct, ResetsAt: resets})
	}
	return liveAgyWindows(windows, now)
}

func agyWindowLabel(group, label string) string {
	kind := strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(label, "-", " ")), " "))
	kind = strings.TrimPrefix(kind, strings.ToLower(group)+" ")
	kind = strings.TrimSuffix(strings.TrimSuffix(kind, " remaining"), " limit")
	switch kind {
	case "5h", "5 hour", "five hour":
		return group + " 5h"
	case "wk", "week", "weekly", "7 day", "seven day":
		return group + " wk"
	default:
		return group + windowLabelSeparator + label
	}
}

// agyModelsLister runs `agy models`; tests replace it.
var agyModelsLister = func(ctx context.Context) ([]byte, error) {
	path, err := exec.LookPath("agy")
	if err != nil {
		return nil, err
	}
	return workerlaunch.ReadProvider(ctx, nil, false, path, "models")
}

// agyGroup names the family of a model ID.
func agyGroup(id string) string {
	id = strings.ToLower(id)
	switch {
	case strings.Contains(id, "orchestrator"):
		return "Orchestrator"
	case strings.Contains(id, "flash"):
		return "Flash"
	case strings.HasPrefix(id, "gemini-") && len(id) > 7 && id[7] >= '0' && id[7] <= '9':
		// gemini-4-carbon-high → "Gemini 4": a generation is one family.
		return "Gemini " + strings.SplitN(strings.TrimPrefix(id, "gemini-"), "-", 2)[0]
	case strings.HasPrefix(id, "claude"):
		return "Claude"
	case strings.HasPrefix(id, "gpt"):
		return "GPT-OSS"
	case strings.HasPrefix(id, "gemini"):
		return "Gemini"
	}
	return ""
}

// agyOfferedGroups lists the families `agy models` offers now.
func agyOfferedGroups(ctx context.Context, now time.Time) ([]string, bool) {
	agyOfferRead.Lock()
	defer agyOfferRead.Unlock()
	agyOffer.Lock()
	at, groups, failed := agyOffer.at, slices.Clone(agyOffer.groups), agyOffer.err
	agyOffer.Unlock()
	agyUsage.Lock()
	spentUntil := agyUsage.spentUntil
	agyUsage.Unlock()
	if !at.IsZero() && (now.Sub(at) < AgyQuotaEvery || now.Before(spentUntil)) {
		// While every family is spent, nothing agy offers changes before
		// a reset.
		return groups, !failed
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := agyModelsLister(ctx)
	agyOffer.Lock()
	defer agyOffer.Unlock()
	agyOffer.at = now
	if err != nil {
		agyOffer.groups, agyOffer.models, agyOffer.err = nil, nil, true
		return nil, false
	}
	groups = nil
	var models []string
	for _, line := range strings.Split(string(out), "\n") {
		id, _, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if id == "" || strings.HasPrefix(id, "Fetching") {
			continue
		}
		if g := agyGroup(id); g != "" {
			models = append(models, id)
			if !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
	}
	agyOffer.groups, agyOffer.models, agyOffer.err = groups, models, false
	return slices.Clone(groups), true
}

// AgyOfferedModels returns the model IDs from the last current agy catalog.
func AgyOfferedModels(now time.Time) []string {
	agyOffer.Lock()
	defer agyOffer.Unlock()
	if agyOffer.at.IsZero() || now.Sub(agyOffer.at) >= FreshFor {
		return nil
	}
	return slices.Clone(agyOffer.models)
}

// AgySeenGroupsFile keeps every family this account was ever offered, so a
// family that disappears is reported as spent rather than forgotten.
func AgySeenGroupsFile() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "marshal", "agy-model-groups.json")
}

func readAgy(now time.Time, seenFile string) Quota {
	return ReadAgyContext(context.Background(), now, seenFile)
}

// ReadAgyContext is ReadAgy with cancellation for both CLI reads.
func ReadAgyContext(ctx context.Context, now time.Time, seenFile string) Quota {
	q := Quota{Provider: "agy", ReadAt: now}
	// Tests that count every provider call turn the background listing off,
	// as they turn off the update check.
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") != "" {
		q.Reason = NotExposed
		return q
	}
	offered, ok := agyOfferedGroups(ctx, now)
	var seen []string
	if ok && seenFile != "" {
		if data, err := os.ReadFile(seenFile); err == nil {
			_ = json.Unmarshal(data, &seen)
		}
	}
	changed := false
	for _, g := range offered {
		if !slices.Contains(seen, g) {
			seen, changed = append(seen, g), true
		}
	}
	if changed && seenFile != "" {
		if data, err := json.Marshal(seen); err == nil {
			_ = writeProviderCache(seenFile, data)
		}
	}
	for _, g := range seen {
		q.Offer = append(q.Offer, ModelGroup{Name: g, Offered: slices.Contains(offered, g)})
	}
	q.AsOf = now
	// The figures agy itself reports, when it answers: every family's
	// 5-hour and weekly percent left and reset time. A signed-out agy has
	// none: it is not signed in, never at its limit.
	windows, signedOut, at := agyUsageWindows(ctx, now)
	if signedOut {
		q.Reason = ReasonNotSignedIn
		return q
	}
	if len(windows) > 0 {
		// The figures are as old as the read that produced them, not as
		// old as this call: a cached reading must not look newer than a
		// limit hit after it was taken.
		q.AsOf = at
		q.Stale = now.Sub(at) >= FreshFor
		if seenFile != "" && at.Equal(now) {
			// Just read: saved for processes that must not run agy.
			saveAgyReading(agyReadingFile(seenFile), at, windows)
		}
		setAgyWindows(&q, windows)
	} else if !ok {
		q.Reason = ReasonQuotaFailed
		q.Err = "Could not read the agy model list."
	}
	return q
}

// A command serializes with other refreshes. CachedAgy needs only the last
// published data and can read it while a refresh is on the wire.
var agyUsageRead sync.Mutex

var agyUsage struct {
	sync.Mutex
	at        time.Time
	windows   []Window
	signedOut bool
	// spentUntil is when the first family of a spent agy has room again;
	// zero while agy has room. No read runs before it, even after use.
	spentUntil time.Time
	// used is set when an agy worker finished after the last read.
	used bool
}

// NoteAgyUsed records that an agy worker finished: the next read may run
// AgyAfterUseEvery after the last one instead of AgyQuotaEvery.
func NoteAgyUsed() {
	agyUsage.Lock()
	agyUsage.used = true
	agyUsage.Unlock()
}

// agyReadDue reports whether a new CLI read is due at now after the one at
// at: AgyQuotaEvery after it, or when agy is spent at the first reset that
// gives a family room again; AgyAfterUseEvery after it once a worker used agy.
func agyReadDue(now, at, spentUntil time.Time, used bool) bool {
	if at.IsZero() {
		return true
	}
	interval := AgyQuotaEvery
	if used {
		interval = AgyAfterUseEvery
	}
	return !now.Before(spentUntil) && now.Sub(at) >= interval
}

// agySpentUntil is when a spent agy has room again: the first time a family
// has none of its spent windows left. It is zero when agy has room, or when
// no reset time is known, so the regular interval applies.
func agySpentUntil(windows []Window, now time.Time) time.Time {
	q := Quota{Provider: "agy", Windows: windows, Known: slices.ContainsFunc(windows, Window.Known)}
	if w, ok := q.AgyBindingAt("", now); !ok || w.LeftPercent > 0 {
		return time.Time{}
	}
	room := map[string]time.Time{}
	for _, w := range windows {
		if w = w.At(now); !w.Known() || w.LeftPercent > 0 {
			continue
		}
		family, _ := SplitLabel(w.Label)
		if w.ResetsAt.After(room[family]) {
			room[family] = w.ResetsAt
		}
	}
	var until time.Time
	for _, at := range room {
		if at.After(now) && (until.IsZero() || at.Before(until)) {
			until = at
		}
	}
	if until.Sub(now) > agyHoldAtMost {
		until = now.Add(agyHoldAtMost)
	}
	return until
}

// agyUsageWindows is agy's /usage figures, whether agy asked for
// authentication instead, and when the figures were read. The output itself
// is never kept: a sign-in prompt carries an OAuth URL with a state token.
func agyUsageWindows(ctx context.Context, now time.Time) ([]Window, bool, time.Time) {
	agyUsageRead.Lock()
	defer agyUsageRead.Unlock()
	agyUsage.Lock()
	at, cached, signedOut := agyUsage.at, slices.Clone(agyUsage.windows), agyUsage.signedOut
	due := agyReadDue(now, at, agyUsage.spentUntil, agyUsage.used)
	agyUsage.Unlock()
	if !due {
		return liveAgyWindows(cached, now), signedOut, at
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := agyUsageLister(ctx)
	signedOut = agyAsksToSignIn(out)
	var windows []Window
	if err == nil && !signedOut {
		windows = parseAgyUsage(out, now)
	}
	agyUsage.Lock()
	agyUsage.at, agyUsage.windows, agyUsage.signedOut = now, windows, signedOut
	agyUsage.spentUntil, agyUsage.used = agySpentUntil(windows, now), false
	agyUsage.Unlock()
	return slices.Clone(windows), signedOut, now
}

// agyReading is agy's last figures as saved for another Marshal process
// (startup readiness, doctor) that must not run agy itself.
type agyReading struct {
	At      time.Time `json:"at"`
	Windows []Window  `json:"windows"`
}

// agyReadingFile is where agy's last figures are kept, beside the families
// file seenFile.
func agyReadingFile(seenFile string) string {
	return filepath.Join(filepath.Dir(seenFile), "agy-usage.json")
}

func saveAgyReading(path string, at time.Time, windows []Window) {
	if data, err := json.Marshal(agyReading{At: at, Windows: windows}); err == nil {
		_ = writeProviderCache(path, data)
	}
}

// CachedAgy is agy's last known figures without running agy: this
// process's own reading, else the one saved beside seenFile by any Marshal
// process. AsOf is when they were read; ok is false when there are none.
func CachedAgy(now time.Time, seenFile string) (Quota, bool) {
	agyUsage.Lock()
	at, windows := agyUsage.at, slices.Clone(agyUsage.windows)
	agyUsage.Unlock()
	windows = liveAgyWindows(windows, now)
	if len(windows) == 0 && seenFile != "" {
		var saved agyReading
		if data, err := os.ReadFile(agyReadingFile(seenFile)); err == nil && json.Unmarshal(data, &saved) == nil {
			at, windows = saved.At, liveAgyWindows(saved.Windows, now)
		}
	}
	if len(windows) == 0 || at.IsZero() || at.After(now) {
		return Quota{}, false
	}
	q := Quota{Provider: "agy", AsOf: at, ReadAt: now, Stale: now.Sub(at) >= FreshFor}
	setAgyWindows(&q, windows)
	return q, true
}

func liveAgyWindows(windows []Window, now time.Time) []Window {
	for i, w := range windows {
		windows[i] = w.At(now)
	}
	return windows
}

func setAgyWindows(q *Quota, windows []Window) {
	q.Windows, q.From = windows, "agy /usage"
	q.Known = slices.ContainsFunc(windows, Window.Known)
	if !q.Known {
		q.Reason, q.Stale = ReasonReset, false
		if slices.ContainsFunc(windows, func(w Window) bool { return w.Disabled }) {
			q.Reason = ReasonDisabled
		}
	}
}

// OfferedNone reports whether a provider with a model offer can run nothing.
func (q Quota) OfferedNone() bool {
	if len(q.Offer) == 0 {
		return false
	}
	for _, g := range q.Offer {
		if g.Offered {
			return false
		}
	}
	return true
}

// resetAgyOffer forgets the cached offer; tests use it.
func resetAgyOffer() {
	agyOffer.Lock()
	agyOffer.at, agyOffer.groups, agyOffer.models, agyOffer.err = time.Time{}, nil, nil, false
	agyOffer.Unlock()
	agyUsage.Lock()
	agyUsage.at, agyUsage.windows, agyUsage.signedOut = time.Time{}, nil, false
	agyUsage.spentUntil, agyUsage.used = time.Time{}, false
	agyUsage.Unlock()
}

// AgyFamily is the quota group of a model, including the separate Argon
// group when agy reports it.
func (q Quota) AgyFamily(model string) string {
	if windows, _ := q.ModelWindows(model); len(windows) > 0 {
		if family, _ := SplitLabel(windows[0].Label); family != "" {
			return family
		}
	}
	switch id := modelSlug(model); {
	case familyMatch("Gemini", id) > 0:
		return "Gemini"
	case familyMatch("Claude and GPT", id) > 0:
		return "Claude and GPT"
	}
	return ""
}

// AgyBindingAt is the tightest window of a group that can still take work.
// Prefer the requested group's reading when it has room. The provider is
// spent only when both standard groups are known spent and no other
// reported group has room.
func (q Quota) AgyBindingAt(preferred string, now time.Time) (Window, bool) {
	if !q.Known {
		return Window{}, false
	}
	groups := map[string][]Window{}
	var order []string
	for _, w := range q.Windows {
		family, _ := SplitLabel(w.Label)
		if family == "" {
			continue
		}
		if len(groups[family]) == 0 {
			order = append(order, family)
		}
		groups[family] = append(groups[family], w)
	}
	if w, ok := tightest(groups[q.AgyFamily(preferred)], now, true); ok && w.LeftPercent > 0 {
		return w, true
	}
	var best Window
	found, allSpent := false, len(groups["Gemini"]) > 0 && len(groups["Claude and GPT"]) > 0
	for _, family := range order {
		w, ok := tightest(groups[family], now, true)
		allSpent = allSpent && ok && w.LeftPercent == 0
		if ok && (!found || w.LeftPercent > best.LeftPercent ||
			w.LeftPercent == best.LeftPercent && w.ResetsAt.Before(best.ResetsAt)) {
			best, found = w, true
		}
	}
	return best, found && (best.LeftPercent > 0 || allSpent)
}
