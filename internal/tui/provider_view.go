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
	// Accounts are the limits for every Codex home.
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
		limit, resets := v.fg("dim", usage.CheckingLimits), ""
		win, known := tightestLimit(q, v.now)
		switch {
		case known && (win.LeftPercent > 0 || !quotaStale(q, v.now) && win.ResetsAt.After(v.now)):
			pct := usageLeft(win)
			text := limitPercent(win.LeftPercent) + " left"
			colour := limitColour(pct)
			if quotaStale(q, v.now) {
				text += " · Stale"
				colour = "dim"
			}
			if label := cleanBoard(windowName(win.Label)); label != "" && c.limit > VisibleLen(text)+1 {
				text = Truncate(label, c.limit-VisibleLen(text)-1) + " " + text
			}
			limit = v.fg(colour, text)
			resets = providerUntil(win.ResetsAt, v.now)
			if q.WindowNotStarted(win, v.now) {
				resets = "not started"
			} else if !win.ResetsAt.After(v.now) {
				resets = "reset time passed"
			}
		case st == "limit":
			limit = v.fg("failed", cleanBoard(p.LastLimitReason))
			resets = providerUntil(p.LimitUntil, v.now)
		case !p.LastLimitAt.IsZero():
			limit = v.fg("dim", cleanBoard(p.LastLimitReason))
			resets = v.fg("dim", "was "+hostAgo(v.now.Sub(p.LastLimitAt)))
		case hasQuota:
			limit = v.fg("dim", q.UnknownLabel())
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
	provider := providerOf(p.Provider)
	q, hasQuota := m.Quotas[provider]
	if !hasQuota && (provider == "agy" || provider == "opencode") {
		q = usage.Quota{Provider: provider, Reason: usage.NotExposed}
		hasQuota = true
	}
	var homes []string
	account := dispatchAccountText(q)
	if len(otherAccounts(m.Accounts, q)) == 0 {
		account = cleanBoard(accountLine(provider, "", q.Plan, q.Email))
	}
	if provider == "codex" {
		homes = v.codexHomeLines(m.Accounts, q, w)
		if len(homes) > 0 {
			account = ""
		}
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
	if reason := cleanBoard(p.CheckUnusable); reason != "" {
		note += " Not used for checks: " + reason + "."
	}
	if win, ok := tightestLimit(q, v.now); ok && (win.LeftPercent > 0 || !quotaStale(q, v.now) && win.ResetsAt.After(v.now)) {
		var details []string
		for _, window := range append([]usage.Window{win}, additionalLimitWindows(q, win, v.now)...) {
			text := cleanBoard(windowName(window.Label)) + " " + limitPercent(window.LeftPercent) + " left"
			if q.WindowNotStarted(window, v.now) {
				text += " · not started"
			}
			details = append(details, text)
		}
		details = append(details, q.Source())
		if age := limitAge(q, v.now); age != "" {
			details = append(details, age)
		}
		if quotaStale(q, v.now) {
			details = append(details, "Stale")
		}
		if account != "" {
			details = append(details, account)
		}
		note += " " + strings.Join(details, " · ") + "."
	} else {
		if hasQuota {
			note += " " + q.UnknownLabel()
			// The account is named even before it has a known window.
			if account != "" {
				note += " · " + account
			}
			note += "."
			if action := limitAction(q); action != "" {
				note += " " + action
			}
		} else {
			note += " Checking usage limits."
		}
	}
	for _, win := range q.Windows {
		if win.Disabled {
			note += " " + cleanBoard(windowName(win.Label)) + " disabled."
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
	out = append(out, "", PadCell("  "+keys, w), "")
	for _, line := range wrapWords(note, w-2) {
		out = append(out, v.fg("dim", PadCell("  "+line, w)))
	}
	if len(homes) > 0 {
		out = append(out, "")
		out = append(out, homes...)
	}
	return out, sel
}

// dispatchAccountText names the account workers run with: its label, plan
// and masked email, else its account key, else "".
func dispatchAccountText(q usage.Quota) string {
	if account := cleanBoard(accountLine(q.Provider, q.Label, q.Plan, q.Email)); account != "" {
		return account
	}
	if q.Account != "" {
		return "Account " + cleanBoard(q.Account)
	}
	return ""
}

// codexHomeLines gives each home a single row, with the dispatch home first;
// one home alone needs no list.
func (v boardVisual) codexHomeLines(accounts []usage.Quota, dispatch usage.Quota, w int) []string {
	var homes []usage.Quota
	if dispatch.Label != "" || dispatch.Account != "" || dispatch.Plan != "" {
		homes = append(homes, dispatch)
	}
	for _, a := range accounts {
		if a.Provider == "codex" && a.Account != dispatch.Account {
			homes = append(homes, a)
		}
	}
	if len(homes) < 2 {
		return nil
	}
	available := max(0, w-6) // three two-cell gaps
	home, plan, limit := available/3, available/7, available/3
	note := available - home - plan - limit
	cell := func(text string, width int) string {
		if !v.unicode() {
			text = hostASCIIText(text)
		}
		return PadRight(Truncate(text, width), width)
	}
	row := func(h, p, l, n string) string {
		return strings.Join([]string{cell(h, home), cell(p, plan),
			cell(l, limit), cell(n, note)}, "  ")
	}
	out := []string{v.sectionHead("Codex homes", -1, w), v.fg("dim", row("home", "plan", "limit", "note"))}
	for _, a := range homes {
		limitText, noteText := limitReason(a), "display only"
		if a.Account == dispatch.Account {
			noteText = "dispatch"
		}
		if win, ok := tightestLimit(a, v.now); ok {
			limitText = cleanBoard(windowName(win.Label)) + " " + limitPercent(win.LeftPercent) + " left"
			if a.WindowNotStarted(win, v.now) {
				limitText += " · not started"
			}
			if quotaStale(a, v.now) {
				noteText += " · Stale"
			}
		}
		out = append(out, row(
			firstNonEmpty(cleanBoard(a.Label), cleanBoard(a.Account), "—"),
			firstNonEmpty(cleanBoard(a.Plan), "—"),
			limitText, v.fg("dim", noteText)))
	}
	return out
}
