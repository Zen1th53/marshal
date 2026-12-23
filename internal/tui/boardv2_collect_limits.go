package tui

import (
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

// buildV2Limits is every provider's limits as rows, one per model family and
// window, with the provider's dispatch state and the rows that decide it. It
// reads the same usage data as the Workers pane. The current planner’s
// model drives its provider row. Other rows follow the worker model.
// Unreported limits have a percentage of -1 and include the reason.
func buildV2Limits(in v2MarshalIn) []vm.ProviderLimits {
	out := make([]vm.ProviderLimits, 0, len(v2ProviderOrder))
	for _, name := range v2ProviderOrder {
		p := in.providerRow(name)
		q, read := in.quota(name)
		l := providerLimits(name, q, read, in.Now)
		if read {
			// The model groups Marshal would use on this provider: its
			// planner's model there and its workers' model.
			applicable := q.MarshalWindows(p.ModelID, in.workerModelID(name))
			for i := range l.Rows {
				if name == "agy" {
					family, _ := usage.SplitLabel(p.Window.Label)
					l.Rows[i].OtherModel = p.Left < 0 || l.Rows[i].Family != family
				} else if i < len(q.Windows) {
					l.Rows[i].OtherModel = !slices.Contains(applicable, q.Windows[i])
				}
			}
		}
		l.Model, l.Reason = p.ModelID, p.Reason
		switch p.State {
		case "in use", "ready":
			l.State = vm.LimitUsable
		case "limit":
			l.State = vm.LimitOut
		case "not signed in":
			l.State = vm.LimitNotSignedIn
		case "not installed":
			// Nothing was read from a CLI that is not there: no figures and
			// no read failure, only the state.
			l.State = vm.LimitNotInstalled
			l.Rows, l.Err = nil, ""
		case "checking":
			l.State, l.Reason = vm.LimitNotChecked, name+" is being checked"
		default:
			l.State = vm.LimitNotChecked
		}
		markDrivingRows(&l, p, q)
		l.Reason = withSpentGroups(l, in.Now)
		l.Dispatch = true
		out = append(out, l)
		for _, account := range in.QuotaAccounts {
			if account.Provider == name && account.Account != q.Account {
				out = append(out, providerLimits(name, account, true, in.Now))
			}
		}
	}
	nameOnlySeveral(out)
	return out
}

// withSpentGroups is l's reason with every spent model group named beside
// it, in the view model's words ("Claude and GPT weekly spent, resets Nov 26
// 09:32"), so the Team views say it even while another group has limit left.
// A provider out of limit already names the spent window of the model it
// runs in its reason; only its other groups are added.
func withSpentGroups(l vm.ProviderLimits, now time.Time) string {
	if l.State != vm.LimitUsable && l.State != vm.LimitOut {
		return l.Reason
	}
	var parts []string
	if l.Reason != "" {
		parts = append(parts, l.Reason)
	}
	for _, spent := range l.Headline(now).Spent {
		if l.State == vm.LimitOut && !l.Rows[spent.Row].OtherModel {
			continue
		}
		parts = append(parts, spent.Text)
	}
	return strings.Join(parts, " · ")
}

func providerLimits(name string, q usage.Quota, read bool, now time.Time) vm.ProviderLimits {
	q.Provider = name
	result := vm.ProviderLimits{Provider: name, Rows: limitRows(q, read, now), Account: q.Account, Label: q.Label, Plan: q.Plan,
		Email: q.Email, AsOf: q.AsOf, ReadAt: q.ReadAt, Err: q.Err, Stale: read && quotaStale(q, now),
		ResetCredits: q.ResetCredits, UsageAllowed: q.UsageAllowed}
	if read {
		if q.Known {
			result.From = q.Source()
		}
	}
	return result
}

// limitRows is a quota as rows. read is false before the first reading.
func limitRows(q usage.Quota, read bool, now time.Time) []vm.LimitRow {
	if !read {
		return []vm.LimitRow{{PercentLeft: -1, Source: usage.CheckingLimits}}
	}
	if !q.Known && (q.Reason == usage.ReasonNotSignedIn || len(q.Offer) == 0 && len(q.Windows) == 0 && q.Reason != usage.ReasonDisabled) {
		return []vm.LimitRow{{PercentLeft: -1, Source: q.UnknownLabel()}}
	}
	var rows []vm.LimitRow
	for _, win := range q.Windows {
		win = win.At(now)
		family, kind := usage.SplitLabel(win.Label)
		observed := win.ObservedAt
		if observed.IsZero() && win.From == "" {
			observed = q.AsOf
		}
		row := vm.LimitRow{Family: family, Window: usage.KindName(kind), PercentLeft: -1, ObservedAt: observed, Source: usage.SourceNotReported,
			Label: windowName(win.Label), Duration: win.Duration}
		if win.Disabled {
			row.Source = usage.ReasonDisabled
		} else if q.Known && reportedLimitWindow(win) {
			row.PercentLeft, row.ResetsAt, row.Source = usageLeft(win), win.ResetsAt, firstNonEmpty(win.From, q.Source())
			row.ExactLeft = &win.LeftPercent
			row.NotStarted = q.WindowNotStarted(win, now)
			if win.ResetPassed(now) {
				row.ResetsAt = time.Time{}
			}
		} else if !q.Known {
			row.Source = q.UnknownLabel()
		}
		rows = append(rows, row)
	}
	if len(rows) > 0 {
		return rows
	}
	// agy without /usage figures: which families it offers is all there is.
	for _, g := range q.Offer {
		src := "agy models: offered"
		if !g.Offered {
			src = "agy models: not offered now"
		}
		rows = append(rows, vm.LimitRow{Family: g.Name, PercentLeft: -1, ObservedAt: q.AsOf, Source: src})
	}
	if len(rows) > 0 {
		return rows
	}
	return []vm.LimitRow{{PercentLeft: -1, Source: q.UnknownLabel()}}
}

// markDrivingRows marks the rows that decide l.State: for a provider out of
// limit, every row that limits its model at 0% (or, when it offers no model
// family at all, every offer row); for a usable one, the model's tightest
// window. A cooldown the provider itself reported, sign-in and install
// states are not decided by a row.
func markDrivingRows(l *vm.ProviderLimits, p v2Provider, q usage.Quota) {
	if p.State == "limit" && q.OfferedNone() && len(q.Windows) == 0 {
		for i := range l.Rows {
			l.Rows[i].Drives = true
		}
		return
	}
	if p.Left < 0 {
		return
	}
	// The rows that limit the model, by the rule dispatch applies; every row
	// when no row can be placed for it.
	limiting := map[string]bool{}
	wins, matched := q.ModelWindows(p.ModelID)
	for _, w := range wins {
		family, kind := usage.SplitLabel(w.Label)
		limiting[family+"|"+usage.KindName(kind)] = true
	}
	applies := func(row vm.LimitRow) bool { return !matched || limiting[row.Family+"|"+row.Window] }
	switch {
	case p.State == "limit" && p.Left == 0:
		family, kind := usage.SplitLabel(p.Window.Label)
		for i, row := range l.Rows {
			if row.PercentLeft == 0 && !row.OtherModel && (applies(row) || row.Family == family && row.Window == usage.KindName(kind)) {
				l.Rows[i].Drives = true
			}
		}
	case l.State == vm.LimitUsable:
		family, kind := usage.SplitLabel(p.Window.Label)
		for i, row := range l.Rows {
			if row.Family == family && row.Window == usage.KindName(kind) && row.PercentLeft == p.Left {
				l.Rows[i].Drives = true
				return
			}
		}
	}
}

// workerModelID is the model id a provider's workers run: its verified
// profile's default, else the model its usage report or CLI named.
func (in v2MarshalIn) workerModelID(name string) string {
	return firstNonEmpty(in.Providers[name].Model, in.Quotas[name].Model, in.Current[name])
}

// providerRowModel is the selected planner's model or the worker model
// Marshal knows for the provider. Only the live chat can name a planner
// model that differs from its normal family.
func (in v2MarshalIn) providerRowModel(name string) string {
	if name == in.marshalProvider() {
		if in.Chat.Live && in.Chat.Provider == name {
			id, _ := in.Chat.runs()
			if !in.Chat.Hosted {
				id = firstNonEmpty(id, in.liveSession().Model)
			}
			if id != "" && !internalReviewModel(id) {
				return id
			}
			if name == "agy" {
				// The live agy CLI fell back to its own default model.
				return ""
			}
		}
		return firstNonEmpty(marshalChatModelID(name), in.marshalModelID(name), in.workerModelID(name))
	}
	return firstNonEmpty(in.workerModelID(name), marshalChatModelID(name))
}

func providerRowQuota(q usage.Quota, model string) usage.Quota {
	q.Windows, _ = q.ModelWindows(model)
	return q
}

// modelBinding uses the applicable model windows whenever the quota
// identifies them, including when those windows have already reset.
func modelBinding(q usage.Quota, model string, now time.Time) (usage.Window, bool) {
	if _, matched := q.ModelWindows(model); matched {
		return q.ModelBindingAt(model, now)
	}
	return q.BindingAt(now)
}

// modelQuota narrows a quota to the windows that apply to the model, even
// if the currently reported windows for that model have reset.
func modelQuota(q usage.Quota, model string) usage.Quota {
	if windows, matched := q.ModelWindows(model); matched {
		q.Windows = windows
	}
	return q
}
