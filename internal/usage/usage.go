// Package usage reads quota reported by provider CLIs and their local files.
package usage

import (
	"math"
	"strconv"
	"time"
)

// FreshFor is how long a report reads as current. Older retained reports
// are marked as old.
const FreshFor = 30 * time.Minute

// Window is one rate-limit window. A known window has a reset time, which
// may have passed. An unknown window has a zero ResetsAt and no percent.
type Window struct {
	Label       string
	LeftPercent float64
	ResetsAt    time.Time
	// Disabled is an explicit provider state without a percentage or reset time.
	Disabled bool `json:",omitempty"`
	// Duration is the window's length when the provider states it (Codex:
	// windowDurationMins); zero when it does not.
	Duration time.Duration
	// ObservedAt is the report time when buckets in a quota were read separately.
	ObservedAt time.Time `json:"-"`
	// From identifies the report when buckets came from different sources.
	From string `json:"-"`
	// LimitID names the limit bucket the window belongs to when the
	// provider reports more than one (Codex rateLimitsByLimitId); "" is the
	// provider's main limit, the only one Binding reads.
	LimitID string
	// LimitModel is the model a named bucket limits (Codex
	// normalModelSlug); "" when it names none, and then the bucket limits
	// no model Marshal runs.
	LimitModel string
}

// Known reports whether the window's percent can be shown.
func (w Window) Known() bool { return !w.Disabled && !w.ResetsAt.IsZero() }

// ResetPassed reports whether this window has reached its own reset time.
func (w Window) ResetPassed(now time.Time) bool {
	return w.Known() && !now.IsZero() && !w.ResetsAt.After(now)
}

// At is the window's reading at now. Keep its reset time as evidence of
// why the previous period's usage no longer applies.
func (w Window) At(now time.Time) Window {
	if w.ResetPassed(now) {
		w.LeftPercent = 100
	}
	return w
}

// WindowNotStarted identifies a reset window or the full-length reset that
// a provider reports before a fresh window starts.
func (q Quota) WindowNotStarted(w Window, now time.Time) bool {
	if w.ResetPassed(now) {
		return true
	}
	if !w.Known() || w.LeftPercent != 100 || w.Duration <= 0 {
		return false
	}
	at := w.ObservedAt
	if at.IsZero() {
		at = q.AsOf
	}
	if at.IsZero() {
		at = now
	}
	offset := w.ResetsAt.Sub(at.Add(w.Duration))
	return offset >= -time.Minute && offset <= time.Minute
}

// UsedShown is whole percent used for callers that take an integer. Only
// a spent window returns 100, even when less than 1 percent remains.
func (w Window) UsedShown() int {
	if w.LeftPercent <= 0 {
		return 100
	}
	return 100 - int(min(100, max(1, math.Floor(w.LeftPercent))))
}

// LeftShown is percent left as display text, without the percent sign.
func (w Window) LeftShown() string {
	left := min(100, max(0, w.LeftPercent))
	switch {
	case left == math.Trunc(left):
		return strconv.FormatFloat(left, 'f', 0, 64)
	case left < 0.05:
		return "<0.1"
	case left < 10:
		return strconv.FormatFloat(left, 'f', 1, 64)
	default:
		return strconv.FormatFloat(math.Floor(left), 'f', 0, 64)
	}
}

// Quota is one provider's quota as last reported. Known is false when no
// window can be shown; Reason then says why.
type Quota struct {
	Provider string
	Windows  []Window
	Known    bool
	Reason   string
	// AsOf is when the provider wrote the figures; zero when unknown.
	AsOf time.Time
	// Stale is set on a Known quota whose figures are FreshFor old or more:
	// still shown, marked as old.
	Stale bool
	// Model is the model the provider last named in the same file the
	// figures came from (Codex: the rollout's newest turn_context), as the
	// provider's own bottom line shows it; "" when it named none.
	Model string
	// Offer is, for a provider that reports no figures but drops a model
	// family while its quota is spent (agy), every family this account has
	// been offered and whether it is offered now.
	Offer []ModelGroup
	// Account names the provider account the figures belong to (a Codex
	// home, for example); "" is the provider's default account, the one
	// its workers run with. An extra Codex home is keyed by its Label.
	Account string
	// Label names the account for a person: a Codex home as "~/.codex-2"
	// (or its base name when outside the home directory); "" when the
	// provider has one account. Never an absolute path.
	Label string
	// Plan is the account's plan as a display label ("Team", "Plus", "Max"),
	// "" when the provider reports none locally.
	Plan string
	// PlanAsOf is when the source that gave Plan was written; zero unknown.
	PlanAsOf time.Time
	// Email is the account email already masked by MaskEmail; never raw.
	Email string
	// ResetCredits is how many limit resets the account can still use, as
	// Codex reports it. Nil is unknown: not sent, or read FreshFor ago or
	// longer. It is never a guessed 0.
	ResetCredits *int
	// UsageAllowed is whether Codex lets the account use its plan now. Nil is
	// unknown, by the same rule; it is never inferred from Windows.
	UsageAllowed *bool
	// From, when set, says where the figures came from, in words a person reads
	// ("codex app-server", "codex session log", "claude config",
	// "agy /usage").
	From string
	// ReadAt is when Marshal last tried to read this quota, whatever the
	// outcome; AsOf stays the time of the figures shown.
	ReadAt time.Time
	// Err is the last read's failure in plain words; the last good figures
	// stay in Windows, marked Stale, while it is set.
	Err string
}

// Binding is the known window closest to its limit: the highest used
// percent, and of equal ones the one that resets first. It returns
// (Window{}, false) when the quota is not known or no window is known.
func (q Quota) Binding() (Window, bool) { return q.BindingAt(time.Time{}) }

// BindingAt is Binding using each window's reading at now.
func (q Quota) BindingAt(now time.Time) (Window, bool) {
	if !q.Known {
		return Window{}, false
	}
	return tightest(q.Windows, now, false)
}

// tightest is the known window with the least left at now. Prefer a future
// reset on a tie. Unless named is set, a window of a named
// limit bucket (LimitID) is not considered: it limits one model, not the
// provider.
func tightest(wins []Window, now time.Time, named bool) (Window, bool) {
	var best Window
	found := false
	for _, w := range wins {
		if !w.Known() || (!named && w.LimitID != "") {
			continue
		}
		w = w.At(now)
		passed, bestPassed := w.ResetPassed(now), best.ResetPassed(now)
		if !found || w.LeftPercent < best.LeftPercent ||
			(w.LeftPercent == best.LeftPercent && (bestPassed && !passed || passed == bestPassed && w.ResetsAt.Before(best.ResetsAt))) {
			best, found = w, true
		}
	}
	return best, found
}

// NotExposed is the reason for a provider that writes no quota locally.
const NotExposed = "not exposed"

// ReadCodex is the quota Codex last wrote under its sessions directory dir;
// an empty dir is unknown.
// The plan is the one the newest report names, as a label.
func ReadCodex(now time.Time, dir string) Quota {
	q := readCodex(now, dir)
	q.Plan = PlanLabel("codex", q.Plan)
	if q.Plan == "" {
		q.PlanAsOf = time.Time{}
	}
	return q
}

// ReadClaude is Claude's quota from its .claude.json file, or from the last
// rate_limit_event MARSHAL recorded in events when that is newer or the file
// has none. An empty events path reads the file alone.
func ReadClaude(now time.Time, file, events string) Quota {
	return readClaudeWithEvents(now, file, events)
}

// ReadAgy is agy's model offer and, when agy answers, its figures. It may
// run `agy models` (at most every two minutes); the families seen are kept
// in seenFile (AgySeenGroupsFile).
func ReadAgy(now time.Time, seenFile string) Quota { return readAgy(now, seenFile) }

// Unexposed is the quota of a provider that writes none locally.
func Unexposed(provider string) Quota { return Quota{Provider: provider, Reason: NotExposed} }

// readClaudeWithEvents is Claude's quota from .claude.json, or from the last
// rate_limit_event MARSHAL recorded when that is newer or the file has none.
// Whichever gives the figures, the account's plan and masked email come
// from the file's oauthAccount (readClaudeAccount).
func readClaudeWithEvents(now time.Time, file, events string) Quota {
	q := readClaude(now, file)
	ev, ok := readClaudeEvents(now, events)
	if ok && (!q.Known || ev.AsOf.After(q.AsOf)) {
		q = ev
	} else if ev.Err != "" {
		if !q.Known {
			q.Reason = ev.Reason
		}
		q.Err = ev.Err
	} else if !q.Known && q.Err == "" && ev.Reason != "" {
		q.Reason = ev.Reason
	}
	q.Email, q.Plan, q.PlanAsOf = readClaudeAccount(file)
	return q
}
