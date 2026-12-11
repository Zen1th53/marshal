package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// LimitWarned records which quota warning was already emitted in a reset
// period. It is presentation state, not persisted provider data.
type LimitWarned struct {
	Until time.Time
	Empty bool
}

func QuotaLeft(win usage.Window) int { return 100 - win.UsedShown() }

func QuotaWindowName(label string) string {
	for _, kind := range []string{"wk", "10080m"} {
		if label == kind {
			return "weekly"
		}
		if group, ok := strings.CutSuffix(label, " "+kind); ok {
			return group + " weekly"
		}
	}
	return label
}

func QuotaResetClock(at, now time.Time) string {
	at = at.In(now.Location())
	if y, m, d := at.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return at.Format("15:04")
	}
	return at.Format("Jan 2 15:04")
}

func QuotaLowWindowText(q usage.Quota, win usage.Window, now time.Time) string {
	prefix := ""
	if q.Stale {
		prefix = "~"
	}
	return fmt.Sprintf("%s %s: %s%d%% left · resets %s", q.Provider, QuotaWindowName(win.Label), prefix, QuotaLeft(win), QuotaResetClock(win.ResetsAt, now))
}

// LowQuotaNotes projects low provider windows and their waiting-work context.
// warned is updated in place so repeated observations do not repeat warnings.
//
// Only the accounts dispatch runs with count: an extra Codex home is shown,
// never warned about.
func LowQuotaNotes(qs []usage.Quota, waitingByProvider map[string]int, warned map[string]LimitWarned, now time.Time) []string {
	var notes []string
	qs = usage.DispatchQuotas(qs)
	// OpenCode Go allowance is model-specific. The provider-wide status is
	// the same when an OpenCode task is waiting for its first reading.
	if _, hasReading := usage.DispatchQuota(qs, "opencode"); hasReading || waitingByProvider["opencode"] > 0 {
		const key = "opencode|provider-wide"
		if _, said := warned[key]; !said {
			notes = append(notes, "opencode "+usage.LimitsNotReported)
			warned[key] = LimitWarned{}
		}
	}
	for _, q := range qs {
		if q.Provider == "opencode" || !q.Known {
			continue
		}
		for _, win := range q.Windows {
			if !win.ResetsAt.After(now) || QuotaLeft(win) >= 20 {
				continue
			}
			key := q.Provider + "|" + q.Account + "|" + win.Label
			waiting := 0
			if QuotaLeft(win) == 0 {
				waiting = waitingByProvider[q.Provider]
			}
			state, said := warned[key]
			if said && now.After(state.Until) {
				said = false
			}
			if said && (state.Empty || waiting == 0) {
				continue
			}
			text := QuotaLowWindowText(q, win, now)
			if waiting > 0 {
				text += ". " + waitingText(qs, q.Provider, waiting, now)
			}
			notes = append(notes, text)
			warned[key] = LimitWarned{Until: win.ResetsAt, Empty: waiting > 0}
		}
	}
	return notes
}

func waitingText(qs []usage.Quota, provider string, n int, now time.Time) string {
	head, them := fmt.Sprintf("%d tasks wait for %s", n, provider), "them"
	if n == 1 {
		head, them = "1 task waits for "+provider, "it"
	}
	best, bestLeft := "", 0
	for _, name := range []string{"codex", "claude", "agy"} {
		if name == provider {
			continue
		}
		if q, ok := usage.DispatchQuota(qs, name); ok {
			live := q
			live.Windows = slices.DeleteFunc(slices.Clone(q.Windows), func(win usage.Window) bool { return !win.ResetsAt.After(now) })
			if win, ok := live.Binding(); ok && QuotaLeft(win) > bestLeft {
				best, bestLeft = name, QuotaLeft(win)
			}
		}
	}
	if best != "" {
		return fmt.Sprintf("%s; %s can take %s (%d%% left).", head, best, them, bestLeft)
	}
	return head + "; no other provider has limit left."
}

// PlanQuotaText is the immutable quota projection used before a run starts.
func PlanQuotaText(qs []usage.Quota, providers []string, tasks int, now time.Time) (text string, low bool) {
	var parts, lows []string
	for _, provider := range providers {
		if provider == "opencode" {
			parts = append(parts, provider+" "+usage.LimitsNotReported)
			continue
		}
		quota, _ := usage.DispatchQuota(qs, provider)
		var windows []usage.Window
		if quota.Known {
			for _, win := range quota.Windows {
				if win.ResetsAt.After(now) {
					windows = append(windows, win)
				}
			}
		}
		if len(windows) == 0 {
			parts = append(parts, provider+" limit unknown")
			continue
		}
		slices.SortStableFunc(windows, func(a, b usage.Window) int { return QuotaLeft(a) - QuotaLeft(b) })
		prefix := ""
		if quota.Stale {
			prefix = "~"
		}
		var figures []string
		for i, win := range windows {
			left := QuotaLeft(win)
			if i >= 2 && left >= 20 {
				continue
			}
			figure := fmt.Sprintf("%s %s%d%% left", QuotaWindowName(win.Label), prefix, left)
			if left < 20 {
				figure += " (resets " + QuotaResetClock(win.ResetsAt, now) + ")"
				lows = append(lows, provider+" "+QuotaWindowName(win.Label))
			}
			figures = append(figures, figure)
		}
		parts = append(parts, provider+" "+strings.Join(figures, ", "))
	}
	noun := "tasks"
	if tasks == 1 {
		noun = "task"
	}
	text = fmt.Sprintf("Limits: %s — this plan has %d %s", strings.Join(parts, " · "), tasks, noun)
	if len(lows) > 0 {
		text += ". Below 20% left: " + strings.Join(lows, ", ") + "."
	}
	return text, len(lows) > 0
}
