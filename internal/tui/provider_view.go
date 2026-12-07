package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// providerPane is the Providers view's one pane: the Board's body, between
// its header and footer.
const providerPane layout.PaneID = "providers"

// providerSnapshot is the Providers view's data: the last overview read
// and when it was read.
type providerSnapshot struct {
	Providers []viewdata.ProviderStatus
	// Installed is a row for each installed provider Providers does not
	// list: never verified, so it has no harness profile yet.
	Installed []viewdata.ProviderStatus
	// Loaded is set once a read has succeeded; At is when the last read
	// finished and Err why it failed, if it did.
	Loaded bool
	At     time.Time
	Err    string
}

// providerPaint is what one frame of the Providers view needs.
type providerPaint struct {
	Snap providerSnapshot
	// Quotas are the latest locally reported usage limits, keyed by provider:
	// the account its workers run with.
	Quotas map[string]usage.Quota
	// Accounts are every account's limits (each Codex home), listed under
	// the selected provider's note.
	Accounts []usage.Quota
	// Selected is the provider the verify key acts on.
	Selected string
	// Busy is the provider whose harness is being verified; Routing the
	// one whose tasks are being routed around it.
	Busy, Routing string
	// Route is the route around Selected waiting for Enter, if any.
	Route providerRoute
	// Verify is the provider whose harness probe waits for Enter.
	Verify string
}

// providerState is a provider's routing state: "limit" while a cooldown
// runs, "unverified" when it was never verified, "re-verify" when its harness
// profile expired, else "ready".
func providerState(p viewdata.ProviderStatus, now time.Time) string {
	switch {
	case providerInLimit(p, now):
		return "limit"
	case p.VerifiedAt.IsZero():
		return "unverified"
	case p.Expired:
		return "re-verify"
	}
	return "ready"
}

// rows is what the view lists and selects: the overview, then the
// installed providers it does not list.
func (s providerSnapshot) rows() []viewdata.ProviderStatus {
	return append(slices.Clone(s.Providers), s.Installed...)
}

// installedRows is a row for each installed provider the overview ps does
// not list, in the first-use card's order: a provider never verified has no
// harness profile, but the owner still sees it, its limit and that [v]
// verifies it. installed is nil before the lookup ran.
func installedRows(ps []viewdata.ProviderStatus, installed map[string]bool) []viewdata.ProviderStatus {
	var out []viewdata.ProviderStatus
	for _, f := range firstUseProviders {
		if !installed[f.name] || slices.ContainsFunc(ps, func(p viewdata.ProviderStatus) bool { return providerWorker(p.Provider) == f.name }) {
			continue
		}
		out = append(out, viewdata.ProviderStatus{Provider: f.name})
	}
	return out
}

// providerInLimit is whether the provider's newest cooldown still runs.
func providerInLimit(p viewdata.ProviderStatus, now time.Time) bool {
	return !p.LimitUntil.IsZero() && p.LimitUntil.After(now)
}

func providerUntil(t, now time.Time) string {
	return t.In(now.Location()).Format("Jan 2 15:04")
}

var providerStateColour = map[string]string{"ready": "merged", "limit": "failed", "re-verify": "waiting", "unverified": "waiting"}

// providerRender paints the Providers view into a w×h body, keeping the
// selected provider in view.
func (v boardVisual) providerRender(m providerPaint, w, h int) []string {
	all, selAt := v.providerLines(m, w)
	scroll := 0
	if selAt >= 0 && selAt >= h-1 {
		scroll = selAt - h + 2
	}
	scroll = min(max(0, scroll), max(0, len(all)-h))
	out := slices.Clone(all[scroll:min(len(all), scroll+h)])
	for i := range out {
		out[i] = PadCell(out[i], w)
	}
	if !v.unicode() {
		out = hostASCII(out, w)
	}
	return out
}

// providerCols are the table's column widths; limit takes what is left.
type providerCols struct{ prov, model, verified, lanes, limit, resets, state int }

func providerColumns(w int) providerCols {
	c := providerCols{prov: 10, model: 22, verified: 12, lanes: 5, resets: 14, state: 10}
	if w < 110 {
		// "limit unknown" fits whole at 80 columns.
		c = providerCols{prov: 9, model: 13, verified: 10, lanes: 5, resets: 12, state: 9}
	}
	fixed := 2 + c.prov + c.model + c.verified + c.lanes + c.resets + c.state + 7
	c.limit = min(32, max(8, w-fixed))
	return c
}

// providerLines lays the view out as the prototype does: the PROVIDERS
// title, one row per provider, the selected provider's keys and a note.
// It also returns the line the selected provider is on, or -1.
func (v boardVisual) providerLines(m providerPaint, w int) ([]string, int) {
	s := m.Snap
	summary := "harness profiles expire after 24 h · Marshal routes new lanes only to ready providers"
	if VisibleLen("PROVIDERS "+summary) > w {
		summary = "profiles expire after 24 h · new lanes go to ready providers"
	}
	out := []string{v.title("PROVIDERS", summary, false, w)}
	if !s.Loaded {
		read := "reading the store…"
		if s.Err != "" {
			read = viewLoadFailed
		}
		return append(out, v.kv("updated", read, w)), -1
	}
	read := "read " + hostAgo(v.now.Sub(s.At)) + " · every 10 s while open"
	if s.Err != "" {
		read = "Couldn't refresh; showing what was read " + hostAgo(v.now.Sub(s.At)) + "."
	}
	out = append(out, v.kv("updated", read, w), "")
	c := providerColumns(w)
	cell := func(s string, n int) string { return PadCell(s, n) }
	row := func(dot, prov, model, verified, lanes, limit, resets, state string) string {
		limitCells := cell(limit, c.limit) + " " + cell(resets, c.resets)
		stateWidth := c.state
		if resets == "" {
			width := c.limit + 1 + c.resets
			extra := min(max(0, VisibleLen(limit)-width), c.state-5)
			limitCells = cell(limit, width+extra)
			stateWidth -= extra
		}
		return strings.Join([]string{cell(dot, 1), cell(prov, c.prov), cell(model, c.model), cell(verified, c.verified),
			fmt.Sprintf("%*s", c.lanes, lanes), limitCells, cell(state, stateWidth)}, " ")
	}
	out = append(out, v.fg("dim", PadCell(row("", "provider", "model", "verified", "lanes", "limit", "resets", "state"), w)))
	rows := s.rows()
	if len(rows) == 0 {
		return append(out, v.fg("dim", PadCell("  no provider is installed on this machine yet", w))), -1
	}
	sel := -1
	var selected *viewdata.ProviderStatus
	for i, p := range rows {
		st := providerState(p, v.now)
		col := providerStateColour[st]
		verified := v.fg("dim", "never")
		if !p.VerifiedAt.IsZero() {
			ago := hostAgo(v.now.Sub(p.VerifiedAt))
			if p.Expired {
				verified = v.fg("waiting", ago)
			} else {
				verified = v.fg("dim", ago)
			}
		}
		q, hasQuota := m.Quotas[providerOf(p.Provider)]
		if !hasQuota && (providerOf(p.Provider) == "agy" || providerOf(p.Provider) == "opencode") {
			q = usage.Quota{Provider: providerOf(p.Provider), Reason: usage.NotExposed}
			hasQuota = true
		}
		limit, resets := v.fg("dim", limitUnknown), v.fg("dim", "—")
		win, known := tightestLimit(q, v.now)
		switch {
		case known:
			pct := usageLeft(win)
			text := limitPercent(win.LeftPercent) + " left"
			colour := limitColour(pct)
			if quotaStale(q, v.now) || !win.ResetsAt.After(v.now) {
				text += " · Stale"
				colour = "dim"
			}
			if label := cleanBoard(win.Label); VisibleLen(text+" · "+label) <= c.limit && label != "" {
				text += " · " + label
			}
			limit = v.fg(colour, text)
			resets = providerUntil(win.ResetsAt, v.now)
			if !win.ResetsAt.After(v.now) {
				resets = "reset time passed"
			}
		case q.Provider == "opencode" && q.Reason == usage.NotExposed, q.Provider == "claude" && q.Source() == usage.ClaudeLimitsNotReported:
			limit, resets = v.fg("dim", limitReason(q)), ""
		case q.Reason == usage.ReasonDisabled:
			limit = v.fg("dim", usage.ReasonDisabled)
		case q.Err != "":
			limit = v.fg("dim", limitUnknown+" · Stale")
		case st == "limit":
			limit = v.fg("failed", cleanBoard(p.LastLimitReason))
			resets = providerUntil(p.LimitUntil, v.now)
		case !p.LastLimitAt.IsZero():
			limit = v.fg("dim", cleanBoard(p.LastLimitReason))
			resets = v.fg("dim", "was "+hostAgo(v.now.Sub(p.LastLimitAt)))
		}
		state := st
		if m.Busy == p.Provider {
			state, col = "verifying", "working"
		}
		glyph := providerGlyph(providerOf(p.Provider), v.unicode())
		if glyph == "" {
			glyph = "●"
		}
		line := row(v.fg(col, glyph), cleanBoard(p.Provider), v.fg("dim", firstNonEmpty(cleanBoard(p.Model), "—")), verified, fmt.Sprint(p.ActiveLanes), limit, resets, v.fg(col, state))
		line = PadCell(line, w)
		if p.Provider == m.Selected {
			sel = len(out)
			selected = &rows[i]
			line = v.bg("sel", line)
		}
		out = append(out, line)
	}
	if selected == nil {
		return out, sel
	}
	p := *selected
	q, hasQuota := m.Quotas[providerOf(p.Provider)]
	if !hasQuota && (providerOf(p.Provider) == "agy" || providerOf(p.Provider) == "opencode") {
		q = usage.Quota{Provider: providerOf(p.Provider), Reason: usage.NotExposed}
		hasQuota = true
	}
	keys := v.bg("rule", "[v]") + " verify harness  " + v.bg("rule", "[r]") + " route around"
	note := ""
	switch providerState(p, v.now) {
	case "limit":
		keys = v.fg("dim", "[v] verify harness · waits for the limit to end") + "  " + v.bg("rule", "[r]") + " route around"
		note = fmt.Sprintf("running %s lanes finish; new work waits for %s or a ready one.", cleanBoard(p.Provider), providerUntil(p.LimitUntil, v.now))
		if reason := cleanBoard(p.LastLimitReason); reason != "" {
			note += " " + reason + "."
		}
	case "unverified":
		note = fmt.Sprintf("%s is installed but not verified yet; [v] verifies it (one model call) before new lanes go to it.", cleanBoard(p.Provider))
	case "re-verify":
		note = fmt.Sprintf("%s's profile expired; [v] verifies %s again before new lanes go to it.", cleanBoard(p.Provider), firstNonEmpty(cleanBoard(p.Model), "its default model"))
	default:
		note = fmt.Sprintf("%s is ready; its profile holds until %s.", cleanBoard(p.Provider), providerUntil(p.ExpiresAt, v.now))
		if p.ExpiresAt.IsZero() {
			note = cleanBoard(p.Provider) + " is ready."
		}
	}
	if win, ok := tightestLimit(q, v.now); ok {
		details := []string{cleanBoard(win.Label), limitPercent(win.LeftPercent) + " left", q.Source()}
		if age := limitAge(q, v.now); age != "" {
			details = append(details, age)
		}
		if quotaStale(q, v.now) || !win.ResetsAt.After(v.now) {
			details = append(details, "Stale")
		}
		if account := dispatchAccountText(q); account != "" {
			details = append(details, account)
		}
		note += " " + strings.Join(details, " · ") + "."
	} else {
		if hasQuota {
			note += " " + limitReason(q)
			// The account is named even before it has a known window.
			if account := dispatchAccountText(q); account != "" {
				note += " · " + account
			}
			note += "."
		} else {
			note += " usage limits have not been read in this session."
		}
	}
	for _, win := range q.Windows {
		if win.Disabled {
			note += " " + cleanBoard(win.Label) + " disabled."
		}
	}
	if q.Err != "" {
		note += " Limit read failed. " + cleanBoard(q.Err)
	}
	switch {
	case m.Busy != "":
		keys = v.fg("waiting", "verifying "+cleanBoard(m.Busy)+"…")
	case m.Routing != "":
		keys = v.fg("waiting", "routing around "+cleanBoard(m.Routing)+"…")
	case m.Verify == p.Provider:
		keys = v.fg("waiting", fmt.Sprintf("Enter to verify %s's harness (calls the model) · Esc cancels", cleanBoard(p.Provider)))
	case m.Route.From == p.Provider:
		keys = v.fg("waiting", fmt.Sprintf("Enter to route %s to %s · Esc cancels", cleanBoard(strings.Join(m.Route.Tasks, ", ")), cleanBoard(m.Route.To)))
	}
	out = append(out, "", PadCell("  "+keys, w))
	for _, line := range wrapWords(note, w-2) {
		out = append(out, v.fg("dim", PadCell("  "+line, w)))
	}
	for _, other := range otherAccountLines(m.Accounts, providerOf(p.Provider), q.Account, v.now) {
		for _, line := range wrapWords(other, w-4) {
			out = append(out, v.fg("dim", PadCell("    "+line, w)))
		}
	}
	return out, sel
}

// dispatchAccountText names the account workers run with: its label, plan
// and masked email, else its account key, else "".
func dispatchAccountText(q usage.Quota) string {
	if account := cleanBoard(accountLine(q.Label, q.Plan, q.Email)); account != "" {
		return account
	}
	if q.Account != "" {
		return "Account " + cleanBoard(q.Account)
	}
	return ""
}

// otherAccountLines is one line per account of provider other than the one
// its workers run with (dispatch): its label, plan and masked email, then
// its tightest limit or why it has none. They are shown only.
func otherAccountLines(accounts []usage.Quota, provider, dispatch string, now time.Time) []string {
	var out []string
	for _, a := range accounts {
		if a.Provider != provider || a.Account == dispatch {
			continue
		}
		text := firstSet(cleanBoard(accountLine(a.Label, a.Plan, a.Email)), "Account "+cleanBoard(a.Account))
		if win, ok := tightestLimit(a, now); ok {
			text += " · " + cleanBoard(win.Label) + " " + limitPercent(win.LeftPercent) + " left"
			if quotaStale(a, now) || !win.ResetsAt.After(now) {
				text += " · Stale"
			}
		} else {
			text += " · " + limitReason(a)
		}
		out = append(out, text+" (shown only; workers do not use it).")
	}
	return out
}
