package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// limitBar is a three-cell bar of pct left: one filled cell per third left,
// rounded, and at least one while anything is left, so the bar and the
// "% left" figure beside it say the same thing.
func limitBar(pct int, unicode bool) string {
	n := min(3, max(0, (pct*3+50)/100))
	if n == 0 && pct > 0 {
		n = 1
	}
	if unicode {
		return strings.Repeat("▓", n) + strings.Repeat("░", 3-n)
	}
	return strings.Repeat("=", n) + strings.Repeat("-", 3-n)
}

// resetIn rounds to the nearest second, minute, hour or day, promoting
// the unit when rounding reaches the next one. The Web Board matches it.
func resetIn(d time.Duration) string {
	if d <= 0 {
		return "now"
	}
	switch {
	case d.Round(time.Second) < time.Minute:
		return fmt.Sprintf("%ds", max(1, d.Round(time.Second)/time.Second))
	case d.Round(time.Minute) < time.Hour:
		return fmt.Sprintf("%dm", d.Round(time.Minute)/time.Minute)
	case d.Round(time.Hour) < 24*time.Hour:
		return fmt.Sprintf("%dh", d.Round(time.Hour)/time.Hour)
	default:
		return fmt.Sprintf("%dd", d.Round(24*time.Hour)/(24*time.Hour))
	}
}

// limitFigure is a known quota's binding window as "58% left ·4d", or
// "~58% left ·4d" when the report is old; pct is the percent left, the same
// quantity the picker and the provider's own CLI show. ok is false when
// nothing is known.
func limitFigure(q usage.Quota, now time.Time) (s string, pct int, ok bool) {
	win, found := tightestLimit(q, now)
	if !found {
		return "", 0, false
	}
	pct = usageLeft(win)
	if win.LeftPercent > 0 {
		pct = max(1, pct)
	}
	prefix := ""
	if quotaStale(q, now) {
		prefix = "~"
	}
	if q.WindowNotStarted(win, now) {
		return prefix + "100% left · not started", pct, true
	}
	return fmt.Sprintf("%s%s left ·%s", prefix, limitPercent(win.LeftPercent), resetIn(win.ResetsAt.Sub(now))), pct, true
}

// tightestLimit compares the current readings of every reported window.
func tightestLimit(q usage.Quota, now time.Time) (best usage.Window, found bool) {
	if !q.Known {
		return best, false
	}
	for _, win := range q.Windows {
		if !reportedLimitWindow(win) {
			continue
		}
		win = win.At(now)
		if !found || tighterLimit(win, best, now) {
			best, found = win, true
		}
	}
	return best, found
}

func reportedLimitWindow(win usage.Window) bool {
	return win.Known() && win.LeftPercent >= 0 && win.LeftPercent <= 100
}

func tighterLimit(win, best usage.Window, now time.Time) bool {
	win, best = win.At(now), best.At(now)
	if win.LeftPercent != best.LeftPercent {
		return win.LeftPercent < best.LeftPercent
	}
	live, bestLive := win.ResetsAt.After(now), best.ResetsAt.After(now)
	if live != bestLive {
		return live
	}
	return win.ResetsAt.Before(best.ResetsAt)
}

// quotaForDisplay is provider's quota for the account its workers run with
// (the vitals and the Providers view show it); the other accounts are
// listed in the Providers view and the PROVIDERS limit lines.
func quotaForDisplay(quotas []usage.Quota, provider string, now time.Time) (usage.Quota, bool) {
	q, found := usage.DispatchQuota(quotas, provider)
	if provider == "opencode" {
		label := q.Label
		q = usage.Unexposed(provider)
		q.Label = label
		return q, true
	}
	return q, found
}

// accountLine shows the account label and plan. Other providers may include
// their masked email, matching the Web Board account details.
func accountLine(provider, label, plan, email string) string {
	if provider == "codex" {
		email = ""
	}
	var parts []string
	for _, p := range []string{label, plan, email} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

func quotaStale(q usage.Quota, now time.Time) bool {
	return q.Stale || q.Err != "" || (!q.AsOf.IsZero() && now.Sub(q.AsOf) >= usage.FreshFor)
}

func limitPercent(left float64) string {
	return (usage.Window{LeftPercent: left}).LeftShown() + "%"
}

func limitAge(q usage.Quota, now time.Time) string {
	if q.AsOf.IsZero() {
		return ""
	}
	return "updated " + hostAgo(max(0, now.Sub(q.AsOf)))
}

// readAgo is how old a stale quota's figures are, in plain words ("read 2h
// ago"), or "" while the reading is not over usage.FreshFor (30 minutes) old
// or its time is unknown: a fresh figure carries no age beside it.
func readAgo(q usage.Quota, now time.Time) string {
	if !q.Stale || q.AsOf.IsZero() {
		return ""
	}
	age := now.Sub(q.AsOf)
	if age <= usage.FreshFor {
		return ""
	}
	return "read " + resetIn(age) + " ago"
}

// limitUnknown is the word for a limit Marshal cannot read: the provider
// may still be usable, so it is never "unavailable".
const limitUnknown = "limit unknown"

// limitColour is the theme colour of a figure with pct left: red at 10% or
// less, amber at 30% or less, plain otherwise.
func limitColour(pct int) string {
	switch {
	case pct <= 10:
		return "failed"
	case pct <= 30:
		return "waiting"
	}
	return ""
}

// limitReason is why a quota is unknown, in plain words. It never includes a
// path, a raw reason code or file content.
func limitReason(q usage.Quota) string {
	p := q.Provider
	switch q.Reason {
	case usage.NotExposed:
		if p == "opencode" {
			return usage.LimitsNotReported
		}
		return p + " does not write its usage limits where Marshal can read them"
	case usage.ReasonDisabled:
		return "agy limits disabled"
	case usage.ReasonNoFile, usage.ReasonNotReported:
		if p == "claude" {
			return usage.ClaudeLimitsNotReported
		}
		return p + " has not reported its usage limits on this machine yet"
	case usage.ReasonStale:
		return p + "'s last usage report is more than a day old"
	case usage.ReasonReset:
		return "the limit reset since " + p + " last reported it"
	case usage.ReasonNotSignedIn, usage.ReasonQuotaDenied:
		return q.UnknownLabel()
	default:
		return p + "'s usage report could not be read"
	}
}

// additionalLimitWindows lists the other reported periods in the same bucket.
func additionalLimitWindows(q usage.Quota, selected usage.Window, now time.Time) []usage.Window {
	if q.Provider == "agy" {
		return nil
	}
	var windows []usage.Window
	for _, w := range q.Windows {
		w = w.At(now)
		if w != selected && w.LimitID == selected.LimitID && reportedLimitWindow(w) {
			windows = append(windows, w)
		}
	}
	return windows
}

func limitAction(q usage.Quota) string {
	switch q.Reason {
	case usage.ReasonNotSignedIn:
		switch q.Provider {
		case "claude":
			return "Run claude auth login, or open Claude Code to renew your login."
		case "codex":
			return "Run codex login for this Codex home."
		}
	case usage.ReasonQuotaCredentials:
		if q.Provider == "claude" {
			return "Check Claude Code's saved login. On macOS, check access to the login Keychain."
		}
	case usage.ReasonGoKeyRejected:
		return "Reconnect your OpenCode account or Go key with opencode auth login."
	case usage.ReasonQuotaDenied:
		return "Open /usage in Claude Code or check usage access with your organization."
	}
	switch q.Provider {
	case "claude":
		if q.Reason == usage.NotExposed {
			return "Check limits in your API provider's console."
		}
		return "Open /usage in Claude Code to check this account."
	case "codex":
		return "Use Refresh limits to ask Codex for a new reading."
	}
	return ""
}

// offerText describes a provider that reports which model families it can
// run instead of figures (agy): "ok: Flash, Claude · out: Gemini 4",
// a short "2/3 ok", and the colour of the worst state.
func offerText(q usage.Quota) (full, short, colour string) {
	var ok, out []string
	for _, g := range q.Offer {
		if g.Offered {
			ok = append(ok, g.Name)
		} else {
			out = append(out, g.Name)
		}
	}
	switch {
	case len(ok) == 0:
		full, colour = "out: "+strings.Join(out, ", "), "failed"
	case len(out) == 0:
		full, colour = "ok: "+strings.Join(ok, ", "), ""
	default:
		full, colour = "ok: "+strings.Join(ok, ", ")+" · out: "+strings.Join(out, ", "), "waiting"
	}
	return full, fmt.Sprintf("%d/%d ok", len(ok), len(q.Offer)), colour
}
