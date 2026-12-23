package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/store"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

// collectV2Marshal fills the Marshal pane, the Workers pane, the readiness checklist and the Marshal segment of the top bar of the Board v2 view model. A field left at its zero
// value renders as "not known yet".
//
// It reads memory only: the live chat, the last usage reading, the provider
// overview, the run panel and the last off-paint probe
// (boardv2_marshal_state.go), which it starts again when that is old.
func (w *Workspace) collectV2Marshal(b *vm.Board) {
	now := b.Now
	if now.IsZero() {
		now = time.Now()
	}
	in := w.v2MarshalInput(now)
	b.Marshal = buildV2Marshal(in)
	b.Marshal.Rate, b.Marshal.RateSamples = w.chatSpeed()
	b.Marshal.Turn = w.chatTurnTime()
	b.Repo = w.branchFacts()
	if b.Marshal.Provider != "" {
		quotas, _ := w.displayUsageQuotas(now)
		q, _ := quotaForDisplay(quotas, b.Marshal.Provider, now)
		q = providerRowQuota(q, in.providerRowModel(b.Marshal.Provider))
		if b.Marshal.Limit5hPct < 0 {
			b.Marshal.Limit5hPct, b.Marshal.Limit5hResets = plannerLimit(q, "5h", now, lastWindowLeft)
			b.Marshal.LimitsStale = b.Marshal.LimitsStale || b.Marshal.Limit5hPct >= 0
		}
		if b.Marshal.WeeklyPct < 0 {
			b.Marshal.WeeklyPct, b.Marshal.WeeklyResets = plannerLimit(q, "weekly", now, lastWindowLeft)
			b.Marshal.LimitsStale = b.Marshal.LimitsStale || b.Marshal.WeeklyPct >= 0
		}
	}
	b.Workers = buildV2Workers(in)
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	for _, row := range b.Workers {
		var status app.ProviderAuthStatus
		switch {
		case row.Tag == "not signed in" || row.Facts.SignIn == "No":
			status = app.AuthStatusNotSignedIn
		case row.SignedIn || row.Facts.SignIn == "Yes":
			status = app.AuthStatusSignedIn
		}
		w.cacheBoardSignIn(rt, row.Provider, in.Checks[row.Provider], status)
	}
	b.Limits = buildV2Limits(in)
	b.Ready = buildV2Ready(in)
	b.Settings = in.Probe.SettingsView
	b.Settings.Rows = append([]settingscatalog.Row(nil), b.Settings.Rows...)
	b.Settings.Changes = append([]settingscatalog.Change(nil), b.Settings.Changes...)
	if b.Settings.Rows == nil {
		b.Settings.Rows = settingscatalog.Rows(marshal.DefaultSettings(), 0)
	}
	// The background settings probe can predate the owner's choice or
	// still be showing catalogue defaults on the first paint.
	if mode := b.Top.WorkMode; mode != "" {
		for i := range b.Settings.Rows {
			row := &b.Settings.Rows[i]
			if row.Key == "work-mode" && row.Value != mode {
				row.Value, row.Effective, row.Next = mode, mode, mode
				row.Source = "project"
			}
		}
	}
	w.addSessionSettings(&b.Settings)
	w.addV2ReadyActions(&b.Ready)
}

// v2MarshalIn is everything the builders read, gathered from memory.
type v2MarshalIn struct {
	Now    time.Time
	Chat   v2Chat
	Probe  v2Probe
	Probed bool
	// SignedOut is each provider known not signed in, with the plain reason;
	// SignedIn each one a read-only check found signed in.
	SignedOut map[string]string
	SignedIn  map[string]bool
	// Current is the model each provider's CLI said it would use.
	Current       map[string]string
	Quotas        map[string]usage.Quota
	QuotaAccounts []usage.Quota
	Providers     map[string]store.ProviderStatus
	Checks        map[string]app.ProviderCheck
	// ChecksOff is set when no provider metadata check will run, so
	// installation comes from the PATH lookup instead of "Checking".
	ChecksOff bool
	// Installed is the first-use lookup, used until the first probe.
	Installed map[string]bool
	Run       bool
	RunState  marshal.RunState
	RunIdle   bool
	Lanes     map[string]int
	Milestone string
	// PlannerWait is what stopped the last try to find the Marshal's engine
	// after the owner was asked, and what to do about it.
	PlannerWait string
}

func (w *Workspace) v2MarshalInput(now time.Time) v2MarshalIn {
	in := v2MarshalIn{Now: now, Chat: w.v2LiveChat()}
	var signedOut map[string]string
	in.Probe, in.Probed, signedOut, in.Current = w.v2MarshalSnapshot(now, in.Chat)
	in.SignedOut = map[string]string{}
	in.SignedIn = map[string]bool{}
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	in.Checks = make(map[string]app.ProviderCheck, len(v2ProviderOrder))
	in.ChecksOff = !w.providerChecksOn(rt)
	in.PlannerWait = w.plannerWait(func(engine string) string { return "Run `/harness verify " + engine + "`" })
	for p := range w.v2AuthUnavailable() {
		in.SignedOut[p] = notSignedInReason(p)
	}
	for _, p := range v2ProviderOrder {
		in.Checks[p] = w.providerCheck(rt, p)
		// The provider check read signed in after every failure it knows of
		// (a failure is newer evidence): the Board's own marks are stale, so
		// they go and cannot return.
		if in.Checks[p].Auth.Status == app.AuthStatusSignedIn && in.Checks[p].Auth.IsFresh(usage.FreshFor, now) {
			delete(signedOut, p)
			w.providerAnswered(p)
			if obs, ok := GetAuthPreflightObservation(p, 0); ok && obs.Status == "NOT_SIGNED_IN" && obs.ObservedAt.Before(in.Checks[p].Auth.ObservedAt) {
				continue
			}
		}
		if obs, ok := GetAuthPreflightObservation(p, 0); ok {
			switch obs.Status {
			case "NOT_SIGNED_IN":
				in.SignedOut[p] = notSignedInReason(p)
			case "SIGNED_IN":
				in.SignedIn[p] = true
			}
		}
	}
	for p, reason := range signedOut {
		in.SignedOut[p] = reason
	}
	if qs, ok := w.usageQuotas(); ok {
		in.QuotaAccounts = qs
		in.Quotas = map[string]usage.Quota{}
		for _, q := range usage.DispatchQuotas(qs) {
			in.Quotas[q.Provider] = q
		}
	}
	if snap := w.prov.paint().Snap; snap.Loaded {
		in.Providers = map[string]store.ProviderStatus{}
		for _, p := range snap.Providers {
			in.Providers[providerWorker(p.Provider)] = p
		}
	}
	in.Installed = w.installedProviders()
	if p := w.marshalPanel(); p != nil {
		state := p.run.State
		if state == "" {
			state = p.State
		}
		in.RunState = state
		in.Run = state != marshal.Closed
		if in.Run {
			in.Probe.Settings.ReviewPolicy = p.run.EffectiveReviewPolicy()
		}
		in.Lanes = liveLanesByProvider(w.liveBoardLanes(p))
		in.RunIdle = !p.Board.Run.Driving && len(in.Lanes) == 0 && p.run.Operation == nil &&
			!w.marshalStepRunning() && !w.manualBuildRunning(p.RunID) && w.manualStage.Load() == nil
	}
	if m := w.milestone.Load(); m != nil && !m.OwnerTurn {
		in.Milestone = m.Now
	}
	return in
}

// marshalProvider is the provider the Marshal runs on: the live chat's, else
// the project's saved choice.
func (in v2MarshalIn) marshalProvider() string {
	if in.Chat.Live && in.Chat.Provider != "" {
		return in.Chat.Provider
	}
	return in.Probe.Lead
}

// liveSession is the probed session of the live chat; zero when there is
// none.
func (in v2MarshalIn) liveSession() usage.Session {
	if !in.Probe.HasSession || !in.Chat.Live {
		return usage.Session{}
	}
	return in.Probe.Session
}

// marshalModel is the displayed model. A conversation in the host has only what
// the host tells about it. Otherwise the model the owner configured for the
// chat (its --model) wins; otherwise a running Codex chat uses its own
// rollout or native report, as the harness and quota can reflect another
// session.
func (in v2MarshalIn) marshalModel(prov string) string {
	if in.Chat.Live && in.Chat.Hosted {
		return v2ModelName(prov, in.marshalModelID(prov))
	}
	if prov == "codex" && in.Chat.Live {
		for _, id := range []string{chatModelArg(in.Chat.Args), in.liveSession().Model, in.Chat.Model} {
			if id != "" && !internalReviewModel(id) {
				return v2ModelName(prov, id)
			}
		}
		return ""
	}
	return v2ModelName(prov, in.marshalModelID(prov))
}

func (in v2MarshalIn) marshalModelDefault(prov string) bool {
	if in.Chat.Live && in.Chat.Hosted {
		return prov == "codex" && in.Chat.Facts != nil && in.Chat.Facts.RunsModel != "" && in.Chat.Facts.Model.ChosenBy == control.ChosenByDefault
	}
	return prov == "codex" && in.Chat.Live && in.Probe.CodexModelDefault &&
		!argsNameModel(in.Chat.Args) && !codexArgsHave(in.Chat.Args, "-p", "--profile") &&
		!codexConfigOverrides(in.Chat.Args, "model")
}

func (in v2MarshalIn) marshalModelLabel(prov string) string {
	return marshalModelWords(in.marshalModel(prov), in.marshalModelDefault(prov))
}

func marshalModelWords(model string, defaulted bool) string {
	if !defaulted {
		return model
	}
	if model == "" {
		return "Codex default (model unknown)"
	}
	return model + " (default)"
}

func (in v2MarshalIn) marshalModelID(prov string) string {
	model, _ := in.Chat.runs()
	switch {
	case in.Chat.Live && in.Chat.Hosted:
		return firstNonReviewModel(model)
	case in.Chat.Live:
		// The probed session comes last, because the provider's newest session
		// may be a worker's or the provider's internal reviewer
		// ("codex-auto-review").
		return firstNonReviewModel(model, in.liveSession().Model)
	case in.Probe.ChosenFor == marshalOwnProvider(prov):
		return firstNonReviewModel(in.Probe.ChosenModel)
	}
	// The model a worker was checked with, or the one the provider's own program
	// would take, says nothing about the Marshal.
	return ""
}

func firstNonReviewModel(ids ...string) string {
	for _, id := range ids {
		if id != "" && !internalReviewModel(id) {
			return id
		}
	}
	return ""
}

// internalReviewModel reports a provider's own reviewer model, which never
// runs the Marshal's conversation.
func internalReviewModel(id string) bool {
	return strings.Contains(strings.ToLower(id), "auto-review")
}

// v2MarshalModelIn gathers just what marshalProvider and marshalModel read:
// the live chat, the last probe, the provider statuses and usage readings.
// The flow collector names the Marshal on the NOW line from it, so the NOW
// line and the top bar's Marshal segment agree.
func (w *Workspace) v2MarshalModelIn(now time.Time) v2MarshalIn {
	in := v2MarshalIn{Now: now, Chat: w.v2LiveChat()}
	in.Probe, in.Probed, _, in.Current = w.v2MarshalSnapshot(now, in.Chat)
	if qs, ok := w.usageQuotas(); ok {
		in.Quotas = map[string]usage.Quota{}
		for _, q := range usage.DispatchQuotas(qs) {
			in.Quotas[q.Provider] = q
		}
	}
	if snap := w.prov.paint().Snap; snap.Loaded {
		in.Providers = map[string]store.ProviderStatus{}
		for _, p := range snap.Providers {
			in.Providers[providerWorker(p.Provider)] = p
		}
	}
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	in.Checks = map[string]app.ProviderCheck{"codex": w.providerCheck(rt, "codex")}
	return in
}

// v2ModelName is a model id as its provider names it: Claude's tier and
// version ("Opus 5.5"), any other id as its long display name.
func v2ModelName(provider, id string) string {
	long, short := modelDisplayName(id)
	if provider == "claude" {
		return short
	}
	return long
}

// chatEffortArg is the reasoning effort the chat was started with: Claude
// Code's --effort, or Codex's -c model_reasoning_effort=...; "" when none.
func chatEffortArg(args []string) string {
	for i, a := range args {
		if a == "--" {
			break
		}
		if v, ok := strings.CutPrefix(a, "--effort="); ok {
			return v
		}
		if a == "--effort" && i+1 < len(args) {
			return args[i+1]
		}
		if a == "-c" && i+1 < len(args) {
			if v, ok := strings.CutPrefix(args[i+1], "model_reasoning_effort="); ok {
				return strings.Trim(v, `"'`)
			}
		}
	}
	return ""
}

// windowLeft is the least percent left of the quota's known windows whose
// label ends in suffix ("5h", "wk"), with that window; -1 when none is known.
func windowLeft(q usage.Quota, suffix string, now time.Time) (int, usage.Window) {
	left, at := -1, usage.Window{}
	if !q.Known {
		return -1, at
	}
	for _, win := range q.Windows {
		_, kind := usage.SplitLabel(win.Label)
		if !win.Known() || usage.KindName(kind) != usage.KindName(suffix) {
			continue
		}
		win = win.At(now)
		if pct := usageLeft(win); left < 0 || pct < left {
			left, at = pct, win
		}
	}
	return left, at
}

func lastWindowLeft(q usage.Quota, window string, now time.Time) (int, usage.Window) {
	var best usage.Window
	for _, win := range q.Windows {
		win = win.At(now)
		_, kind := usage.SplitLabel(win.Label)
		if reportedLimitWindow(win) && win.LeftPercent > 0 && now.Sub(win.ResetsAt) < usage.FreshFor &&
			usage.KindName(kind) == window && (!best.Known() || tighterLimit(win, best, now)) {
			best = win
		}
	}
	if best.Known() {
		return usageLeft(best), best
	}
	return -1, usage.Window{}
}

// plannerLimit follows the binding window through its reported resets.
// Only the model-filtered quota that supplied the headline participates.
func plannerLimit(q usage.Quota, kind string, now time.Time, read func(usage.Quota, string, time.Time) (int, usage.Window)) (int, []vm.LimitReset) {
	left, win := read(q, kind, now)
	var resets []vm.LimitReset
	for pct := left; pct >= 0 && pct < 100 && win.ResetsAt.After(now); {
		now = win.ResetsAt
		pct, win = read(q, kind, now)
		if pct >= 0 {
			resets = append(resets, vm.LimitReset{At: now, PercentLeft: pct})
		}
	}
	return left, resets
}

// buildV2Marshal is the Marshal pane and the top bar's Marshal segment.
func buildV2Marshal(in v2MarshalIn) vm.Marshal {
	m := vm.Marshal{ContextPct: -1, Limit5hPct: -1, WeeklyPct: -1}
	prov := in.marshalProvider()
	m.Provider = prov
	m.InUse = in.Chat.Live
	if prov == "" {
		return m
	}
	session := in.liveSession()
	q, _ := in.quota(prov)
	q = providerRowQuota(q, in.providerRowModel(prov))
	m.Model = in.marshalModel(prov)
	m.ModelDefault = in.marshalModelDefault(prov)
	_, m.Effort = in.Chat.runs()
	if in.Chat.Facts != nil {
		m.Connection = in.Chat.Facts.Connection
	}
	if !in.Chat.Hosted {
		m.Effort = firstNonEmpty(session.Effort, m.Effort)
	}
	if used, size, ok := in.Chat.context(); ok {
		m.ContextUsed, m.ContextWindow = used, size
		if size > 0 {
			m.ContextPct = vm.ContextPercent(int64(used), int64(size))
		}
	} else if session.ContextUsed > 0 {
		m.ContextUsed = session.ContextUsed
		if session.ContextWindow > 0 {
			m.ContextWindow = session.ContextWindow
			m.ContextPct = vm.ContextPercent(int64(session.ContextUsed), int64(session.ContextWindow))
		}
	}
	if f := in.Chat.Facts; f != nil && f.Usage != nil {
		m.Answer = vm.TokenSplit{Input: f.Usage.InputTokens, CacheRead: f.Usage.CacheReadTokens, CacheWrite: f.Usage.CacheWriteTokens, Output: f.Usage.OutputTokens}
	}
	m.Limit5hPct, m.Limit5hResets = plannerLimit(q, "5h", in.Now, windowLeft)
	m.WeeklyPct, m.WeeklyResets = plannerLimit(q, "weekly", in.Now, windowLeft)
	m.LimitsStale = quotaStale(q, in.Now)
	m.Doing = v2Doing(in)
	return m
}

// v2Doing is what the Marshal does, in a few words.
func v2Doing(in v2MarshalIn) string {
	if in.Run && in.RunIdle {
		return ""
	}
	if in.Milestone != "" {
		return in.Milestone
	}
	if in.Run {
		switch in.RunState {
		case marshal.Drafting:
			return "planning the tasks"
		case marshal.Approved:
			return "starting the run"
		case marshal.Dispatching:
			return "watching the workers"
		case marshal.Reviewing:
			return "reviewing hand-ins"
		case marshal.Merging:
			return "merging"
		case marshal.Verifying:
			return "verifying the run"
		}
	}
	return ""
}

// v2Provider is one provider's state as the Workers pane and the checklist
// read it.
type v2Provider struct {
	Name           string
	Installed      bool
	InstalledKnown bool
	SignedIn       bool
	// State is one of: checking, not installed, not signed in, limit,
	// in use, ready, unchecked.
	State  string
	Reason string
	Until  time.Time
	Left   int // percent left of the binding window; -1 unknown
	Window usage.Window
	Lanes  int
	Model  string
	// ModelID is the model id its workers run ("" unknown): the binding
	// window is that model's tightest, as dispatch reads it.
	ModelID string
}

func (in v2MarshalIn) provider(name string) v2Provider {
	if name == "agy" {
		return in.agyProviderRow(in.workerModelID(name))
	}
	return in.providerRunning(name, in.workerModelID(name))
}

func (in v2MarshalIn) agyProviderRow(preferred string) v2Provider {
	q, read := in.quota("agy")
	win, known := q.AgyBindingAt(preferred, in.Now)
	// A provider-wide cooldown can be overridden by a reading of the
	// group that can take work, even if it isn't the configured default.
	model := preferred
	if known && win.LeftPercent > 0 {
		switch family, _ := usage.SplitLabel(win.Label); family {
		case "Gemini":
			model = usage.MarshalFamilyModel("agy")
		case "Claude and GPT":
			model = "claude"
		default:
			model = strings.ReplaceAll(strings.ToLower(family), " ", "-")
		}
	}
	p := in.providerWithLimit("agy", model, q, read, win, known)
	p.ModelID = preferred
	return p
}

// marshalSide is provider for the Marshal's own role: its limit is judged on
// the model the Marshal chat runs (agy: Gemini 4 Neon, marshalChatModelID),
// not the worker's model, so an agy whose "Claude and GPT" family is spent
// still leads on Gemini as the picker and the chat launch say.
func (in v2MarshalIn) marshalSide(name string) v2Provider {
	model := marshalChatModelID(name)
	if model == "" {
		return in.provider(name)
	}
	p := in.providerRunning(name, model)
	// With no figures, the offer is all there is: the Marshal's own family
	// not offered means the Marshal cannot run, as the picker says.
	if q, ok := in.Quotas[name]; ok && p.Left < 0 && (p.State == "ready" || p.State == "in use" || p.State == "unchecked") {
		if offered, listed := q.FamilyOffered(model); listed && !offered {
			p.State, p.Reason = "limit", name+" offers no "+usage.OfferFamily(model)+" model now"
		}
	}
	return p
}

// providerRunning is provider with its limit judged on modelID.
func (in v2MarshalIn) providerRunning(name, modelID string) v2Provider {
	q, read := in.quota(name)
	win, known := modelBinding(q, modelID, in.Now)
	return in.providerWithLimit(name, modelID, q, read, win, known)
}

func (in v2MarshalIn) providerRow(name string) v2Provider {
	modelID := in.providerRowModel(name)
	if name == "agy" {
		return in.agyProviderRow(modelID)
	}
	q, read := in.quota(name)
	win, known := q.ModelBindingAt(modelID, in.Now)
	return in.providerWithLimit(name, modelID, q, read, win, known)
}

func (in v2MarshalIn) providerWithLimit(name, modelID string, q usage.Quota, hasQuota bool, win usage.Window, known bool) v2Provider {
	p := v2Provider{Name: name, Left: -1, Lanes: in.Lanes[name]}
	installed := in.Probe.Installed
	if !in.Probed {
		installed = in.Installed
	}
	if installed != nil {
		p.Installed, p.InstalledKnown = installed[name], true
	}
	st, listed := in.Providers[name]
	p.ModelID = modelID
	if known {
		p.Left, p.Window = usageLeft(win), win
	}
	p.Model = v2ModelName(name, firstNonEmpty(st.Model, q.Model))
	live := in.Chat.Live && in.Chat.Provider == name
	if live {
		// A live Marshal session on this provider proves it is installed
		// and signed in (board v2 U5).
		p.Installed, p.InstalledKnown = true, true
	}
	switch {
	case !p.InstalledKnown:
		p.State = "checking"
		return p
	case !p.Installed:
		p.State, p.Reason = "not installed", name+" is not installed. Install it: "+installHint(name)
		return p
	}
	signIn, _ := in.providerAuth(name)
	if reason, out := in.signedOut(name, q, live); out {
		p.State, p.Reason = "not signed in", reason
		return p
	}
	p.SignedIn = live || signIn == "Yes" || in.SignedIn[name] || (listed && !st.VerifiedAt.IsZero() && !st.Expired) ||
		(hasQuota && q.Known && !q.Stale) || anyOffered(q)
	switch {
	case listed && providerInLimit(st, in.Now) && !usage.FamilyRoomAfter(q, modelID, st.LastLimitAt, in.Now):
		p.State, p.Until = "limit", st.LimitUntil
		p.Reason = fmt.Sprintf("%s is at its limit until %s", name, providerUntil(st.LimitUntil, in.Now))
	case (p.Left == 0 && !q.Stale) || q.OfferedNone():
		// Only a current reading blocks: an old 0% may predate a reset
		// the provider has not written yet (the picker's rule).
		p.State, p.Until = "limit", p.Window.ResetsAt
		p.Reason = name + " has no quota left"
		if family, _ := usage.SplitLabel(p.Window.Label); family != "" && p.Left == 0 {
			p.Reason += " for " + family
		}
		if !p.Window.ResetsAt.IsZero() {
			p.Reason += " until " + providerUntil(p.Window.ResetsAt, in.Now)
		}
	case live:
		p.State = "in use"
	case p.SignedIn:
		p.State = "ready"
	default:
		p.State, p.Reason = "unchecked", "not checked yet; a check is one model call"
	}
	return p
}

// anyOffered is whether a provider that lists its model offer (agy) offers
// any family now: it answered, so it is signed in.
func anyOffered(q usage.Quota) bool {
	for _, g := range q.Offer {
		if g.Offered {
			return true
		}
	}
	return false
}

// buildV2Workers is the Workers pane: one row per provider.
func buildV2Workers(in v2MarshalIn) []vm.Worker {
	out := make([]vm.Worker, 0, len(v2ProviderOrder))
	for _, name := range v2ProviderOrder {
		p := in.providerRow(name)
		row := vm.Worker{Provider: name, Glyph: providerGlyph(name, true), LeftPct: p.Left, Installed: p.Installed, SignedIn: p.SignedIn, Reason: p.Reason, Detail: p.Model}
		row.FirstRun = firstRunState(p, in.Now)
		if p.Name == "opencode" {
			row.FirstRun = "worker only · " + row.FirstRun
		}
		row.Facts = in.providerFacts(name)
		switch {
		case p.Lanes > 0 && p.Installed:
			row.Tag, row.TagTone = fmt.Sprintf("%d lanes", p.Lanes), vm.ToneOK
			if p.Lanes == 1 {
				row.Tag = "1 lane"
			}
		case p.State == "in use":
			row.Tag, row.TagTone = "in use", vm.ToneOK
		case p.State == "ready" && in.Run:
			row.Tag, row.TagTone = "spare", vm.ToneMuted
		case p.State == "ready":
			row.Tag, row.TagTone = "ready", vm.ToneOK
		case p.State == "not installed":
			row.Tag, row.TagTone = "not installed", vm.ToneMuted
		case p.State == "not signed in":
			row.Tag, row.TagTone = "not signed in", vm.ToneWarn
		case p.State == "limit":
			row.Tag, row.TagTone = "at limit", vm.ToneBad
			if !p.Until.IsZero() {
				row.Detail = "until " + resetClock(p.Until, in.Now)
			}
		case p.State == "unchecked":
			row.Tag, row.TagTone = "checked on first use", vm.ToneMuted
		default:
			row.Tag, row.TagTone = "checking", vm.ToneMuted
		}
		if p.Left >= 0 {
			if p.State != "limit" {
				row.Detail = joinDot(row.Detail, windowName(p.Window.Label))
			}
			if p.Left <= 30 && (row.TagTone == vm.ToneOK || row.TagTone == vm.ToneMuted) {
				row.TagTone = vm.ToneWarn
			}
		}
		out = append(out, row)
	}
	return out
}

// firstRunState is one provider's row of the first-run screen, the one text
// both the terminal and the Web print: its sign-in state, and for a provider
// that is not signed in or not installed, how to fix that.
func firstRunState(p v2Provider, now time.Time) string {
	switch p.State {
	case "not installed":
		return "not installed · " + installHint(p.Name)
	case "not signed in":
		return "not signed in · " + signInHint(p.Name)
	case "limit":
		s := "signed in · at its limit"
		if !p.Until.IsZero() {
			s += " until " + resetClock(p.Until, now)
		}
		return s
	case "in use", "ready":
		return "signed in"
	case "unchecked":
		return "installed · checked when a plan first uses it"
	}
	return "checking"
}

func (in v2MarshalIn) providerFacts(name string) *vm.ProviderFacts {
	check := in.Checks[name]
	facts := &vm.ProviderFacts{Installation: "Checking", SignIn: "Unknown"}
	if !check.CheckedAt.IsZero() {
		facts.Installation = "No"
		if check.Installed {
			facts.Installation, facts.Version = "Yes", check.Version
			if check.Version == "" {
				facts.Version = "Version unavailable"
			}
		}
	} else if in.ChecksOff {
		// No check will run: say what the PATH lookup found, and that the
		// version check is off.
		facts.Installation = "Unknown"
		if p := in.provider(name); p.InstalledKnown {
			facts.Installation = "No"
			if p.Installed {
				facts.Installation, facts.Version = "Yes", "Version check off"
			}
		}
	}
	facts.SignIn, facts.AuthSource = in.providerAuth(name)
	profile := in.Providers[name]
	if !profile.VerifiedAt.IsZero() && !profile.ExpiresAt.IsZero() {
		facts.VerifiedAt, facts.VerifiedTill = profile.VerifiedAt, profile.ExpiresAt
	}
	return facts
}

// signedOut is the one rule for "this provider is not signed in", with the
// plain reason: the Board's provider row and build admission
// (providerSignedOut) both use it, so a build never starts on a provider
// the Board shows as signed out. q is the provider's limits reading as the
// row shows it; live is a live Marshal session on the provider, which
// proves a sign-in against anything but a newer explicit "No".
func (in v2MarshalIn) signedOut(name string, q usage.Quota, live bool) (reason string, out bool) {
	signIn, _ := in.providerAuth(name)
	if signIn == "No" {
		return notSignedInReason(name), true
	}
	if live || signIn == "Yes" {
		return "", false
	}
	if reason, out := in.SignedOut[name]; out {
		return reason, true
	}
	if q.Reason == usage.ReasonNotSignedIn {
		// agy's limits report asked for authentication: signed out, not
		// at a limit. Only the plain reason is shown, never its sign-in URL.
		return notSignedInReason(name), true
	}
	return "", false
}

func (in v2MarshalIn) providerAuth(name string) (signIn, source string) {
	q := in.Quotas[name]
	auth := in.Checks[name].Auth
	profile := in.Providers[name]
	switch {
	case name != "codex" && q.Reason == usage.ReasonNotSignedIn && (auth.ObservedAt.IsZero() || q.ReadAt.After(auth.ObservedAt)):
		return "No", "Provider limit report"
	case auth.Status == app.AuthStatusNotSignedIn && (name == "codex" || !q.AsOf.After(auth.ObservedAt) || quotaStale(q, in.Now)):
		return "No", auth.Source
	case auth.Status == app.AuthStatusSignedIn && auth.IsFresh(usage.FreshFor, in.Now):
		return "Yes", auth.Source
	case name != "codex" && !q.AsOf.IsZero() && !quotaStale(q, in.Now) && (q.Known || anyOffered(q)):
		return "Yes", q.Source()
	case name == "claude" && in.Chat.Provider == name && !in.liveSession().AsOf.IsZero() && in.Now.Sub(in.liveSession().AsOf) < usage.FreshFor:
		return "Yes", "Recent Claude session"
	case name != "codex" && !profile.VerifiedAt.IsZero() && !profile.ExpiresAt.IsZero() && in.Now.Before(profile.ExpiresAt):
		return "Unknown", "Recent successful harness check"
	case name == "codex" && (auth.Status == app.AuthStatusError || auth.Status == app.AuthStatusTimeout || auth.Status == app.AuthStatusUnsupported):
		return "Unknown", "Codex could not confirm sign-in"
	}
	return "Unknown", ""
}

func (in v2MarshalIn) quota(name string) (usage.Quota, bool) {
	if name == "opencode" {
		// The Go subscription allowance does not describe the selected
		// workspace's models. It is not a provider-wide Board limit.
		q := usage.Unexposed(name)
		q.Label = in.Quotas[name].Label
		return q, true
	}
	q, ok := in.Quotas[name]
	if name == "codex" {
		q = quotaAfterCodexAuth(q, in.Checks[name], in.Now)
	}
	return q, ok
}

func quotaAfterCodexAuth(q usage.Quota, check app.ProviderCheck, now time.Time) usage.Quota {
	if check.Auth.Status == app.AuthStatusNotSignedIn {
		q.Windows, q.Known, q.Stale, q.Err = nil, false, false, ""
		q.Reason = usage.ReasonNotSignedIn
		return q
	}
	if check.SignedOutAt.IsZero() {
		return q
	}
	q.Windows = slices.Clone(q.Windows)
	q.Known, q.Stale = false, false
	for i, w := range q.Windows {
		observed := w.ObservedAt
		if observed.IsZero() && w.From == "" {
			observed = q.AsOf
		}
		if !observed.After(check.SignedOutAt) {
			// Keep the bucket identity so a model cannot inherit the
			// main account's new quota while its own is still unknown.
			q.Windows[i].LeftPercent, q.Windows[i].ResetsAt = 0, time.Time{}
		} else if w.Known() {
			q.Known = true
			q.Stale = q.Stale || q.Err != "" || now.Sub(observed) >= usage.FreshFor
		}
	}
	if !q.Known && !q.AsOf.After(check.SignedOutAt) {
		q.Reason, q.Err = usage.ReasonNotReported, ""
	}
	return q
}

// codexHomeWithRoom describes the best current alternative for the worker model.
func (in v2MarshalIn) codexHomeWithRoom(modelID string) string {
	var label string
	best := usage.Window{LeftPercent: 30}
	for _, q := range in.QuotaAccounts {
		if q.Provider != "codex" || q.Account == "" || q.Label == "" || quotaStale(q, in.Now) {
			continue
		}
		if win, ok := q.ModelBindingAt(modelID, in.Now); ok && win.LeftPercent > best.LeftPercent {
			label, best = q.Label, win
		}
	}
	if label == "" {
		return ""
	}
	return " · " + label + " has " + best.LeftShown() + "%"
}

// buildV2Ready is the first-open checklist: the Marshal, each installed
// worker provider, the platform, the repository and the browser, then the
// telemetry choice and the project's defaults. Checks that need a probe are
// left out until the first probe finished.
func buildV2Ready(in v2MarshalIn) vm.Readiness {
	var r vm.Readiness
	add := func(c vm.Check) { r.Checks = append(r.Checks, c) }
	settings := in.Probe.Settings
	if !in.Probe.HasSettings {
		settings = marshal.DefaultSettings()
	}
	limits, globalCap := marshal.EffectiveWorkerLimits(settings)
	if in.Probed {
		verdict := in.readiness()
		if verdict.Blocker != "" {
			add(vm.Check{Mark: "bad", Label: "Readiness", Text: startup.NoProviderBlockerFor(verdict.Blocker, startup.NoProviderAfterReadiness), Tag: "action"})
		}
		guaranteeMark := "ok"
		if verdict.NeedsConfirmation {
			guaranteeMark = "warn"
		}
		add(vm.Check{Mark: guaranteeMark, Label: "Guarantee", Text: verdict.Guarantee})
	}

	// The Marshal.
	if prov := in.marshalProvider(); prov == "" {
		if in.Probed {
			add(vm.Check{Mark: "bad", Label: "Marshal", Text: "no Marshal provider chosen yet", Tag: "choose", Hint: "m picks the provider the Marshal runs on"})
		}
	} else {
		p := in.marshalSide(prov)
		name := prov
		if model := in.marshalModelLabel(prov); model != "" {
			name += " · " + model
		}
		switch p.State {
		case "in use":
			add(vm.Check{Mark: "ok", Label: "Marshal", Text: name + " · signed in", Tag: "in use"})
		case "ready":
			add(vm.Check{Mark: "ok", Label: "Marshal", Text: name + " · signed in", Tag: "ready"})
		case "not installed":
			hint := "put " + prov + " on PATH, or m picks another provider"
			if spec, ok := providerspec.Lookup(prov); ok && spec.InstallHint != "" {
				hint = "install " + prov + ": " + spec.InstallHint + " · or m picks another provider"
			}
			add(vm.Check{Mark: "bad", Label: "Marshal", Text: prov + " is not installed", Tag: "install", Hint: hint})
		case "not signed in":
			add(vm.Check{Mark: "warn", Label: "Marshal", Text: prov + " is installed but not signed in", Tag: "action", Hint: signInHint(prov)})
		case "limit":
			add(vm.Check{Mark: "warn", Label: "Marshal", Text: p.Reason, Tag: "limit", Hint: "m picks another provider"})
		case "checking":
			add(vm.Check{Mark: "warn", Label: "Marshal", Text: name + " · checking", Tag: "checking"})
		default:
			add(vm.Check{Mark: "ok", Label: "Marshal", Text: name + " · checked when a plan first uses it", Tag: "ready"})
		}
	}

	// Workers: each installed provider.
	installed := 0
	for _, name := range v2ProviderOrder {
		p := in.provider(name)
		if name == "codex" {
			// Readiness describes what new tasks are set up to use.
			// The latest provider session can be Codex's internal reviewer.
			configured, _ := settings.WorkerDefault(name)
			id := firstNonReviewModel(configured, in.Providers[name].Model, in.Quotas[name].Model, in.Current[name])
			p = in.providerRunning(name, id)
			p.Model = v2ModelName(name, id)
		}
		if !p.Installed {
			continue
		}
		installed++
		q, _ := in.quota(name)
		who := name
		if name == "codex" && q.Label != "" && severalAccounts(in.QuotaAccounts, name) {
			who += " " + q.Label
		}
		head := who
		if p.Model != "" {
			head += " " + p.Model
		}
		if n := limits[name]; n > 0 {
			head += fmt.Sprintf(" · up to %d at once", n)
		}
		workerQuota := modelQuota(q, p.ModelID)
		if name == "agy" {
			family, _ := usage.SplitLabel(p.Window.Label)
			workerQuota.Windows = nil
			for _, window := range q.Windows {
				if group, _ := usage.SplitLabel(window.Label); group == family {
					workerQuota.Windows = append(workerQuota.Windows, window)
				}
			}
		}
		wk, wkWin := windowLeft(workerQuota, "wk", in.Now)
		alternate := ""
		if name == "codex" && (p.State == "limit" || wk >= 0 && wk <= 30) {
			alternate = in.codexHomeWithRoom(p.ModelID)
		}
		limitNote := ""
		if name == "opencode" {
			limitNote = " · " + usage.LimitsNotReported
		}
		switch {
		case p.State == "not signed in":
			add(vm.Check{Mark: "warn", Label: "Workers", Text: who + " is installed but not signed in" + limitNote, Tag: "action", Hint: signInHint(name)})
		case p.State == "limit":
			text := p.Reason
			if name == "codex" {
				text = who + strings.TrimPrefix(text, name) + alternate
			}
			add(vm.Check{Mark: "warn", Label: "Workers", Text: text + limitNote, Tag: "limit"})
		case p.State == "unchecked":
			add(vm.Check{Mark: "ok", Label: "Workers", Text: who + " is installed · checked when a plan first uses it" + alternate + limitNote, Tag: "ready"})
		case wk >= 0 && wk <= 30:
			text := fmt.Sprintf("%s signed in · weekly %d%% left", who, wk)
			if !wkWin.ResetsAt.IsZero() {
				text += " · resets " + resetClock(wkWin.ResetsAt, in.Now)
			}
			add(vm.Check{Mark: "warn", Label: "Workers", Text: text + alternate, Tag: "low"})
		default:
			add(vm.Check{Mark: "ok", Label: "Workers", Text: head + limitNote, Tag: "ready"})
		}
	}
	if !in.Probed {
		return v2Count(r, in, limits, globalCap)
	}
	if installed == 0 {
		add(vm.Check{Mark: "bad", Label: "Workers", Text: "no provider CLI is installed", Tag: "install", Hint: providerInstallListHint() + " · then wait a moment: this page checks again by itself"})
	}

	// Platform: the confinement refusal a worker would stop on.
	if in.Probe.PlatformOK {
		add(vm.Check{Mark: "ok", Label: "Platform", Text: in.Probe.Platform + " · workers can run here", Tag: "ready"})
	} else {
		add(vm.Check{Mark: "bad", Label: "Platform", Text: in.Probe.Platform + " · workers cannot run here", Tag: "blocked", Hint: in.Probe.PlatformWhy})
	}

	// Repo.
	if repo := in.Probe.Repo; !repo.OK {
		add(vm.Check{Mark: "warn", Label: "Repo", Text: "not a git repository", Tag: "action", Hint: "workers start from a commit: git init and commit first"})
	} else {
		text, mark, tag, hint := "clean", "ok", "ready", ""
		if repo.Changed > 0 {
			text = fmt.Sprintf("%d changed", repo.Changed)
			mark, tag, hint = "warn", "changed", "workers start from the last commit; commit what they should see"
		}
		text += " · " + firstNonEmpty(repo.Branch, "detached")
		if repo.Head != "" {
			text += " @ " + repo.Head
		}
		add(vm.Check{Mark: mark, Label: "Repo", Text: text, Tag: tag, Hint: hint})
		if len(repo.NoIdentity) > 0 {
			add(vm.Check{Mark: "bad", Label: "Git identity", Text: "Git has no " + strings.Join(repo.NoIdentity, " and ") + " here: builds are refused until it is set", Tag: "action",
				Hint: "set them; this page checks again by itself: " + strings.ReplaceAll(doctor.GitIdentityFix, "\n", " ; ")})
		}
	}

	// Browser: no display is not a fault; links are shown instead.
	if in.Probe.Browser {
		add(vm.Check{Mark: "ok", Label: "Browser", Text: "links open in your browser", Tag: "ready"})
	} else {
		add(vm.Check{Mark: "ok", Label: "Browser", Text: "no display: links are shown on the Board", Tag: "ready"})
	}
	return v2Count(r, in, limits, globalCap)
}

// providerInstallListHint lists every supported provider CLI with its install
// hint from the provider table, for the Readiness install row.
func providerInstallListHint() string {
	specs := providerspec.All()
	parts := make([]string, 0, len(specs))
	for _, spec := range specs {
		if spec.InstallHint != "" {
			parts = append(parts, spec.Binary+": "+spec.InstallHint)
		} else {
			parts = append(parts, spec.Binary)
		}
	}
	return "install one: " + strings.Join(parts, " · ")
}

// v2Count finishes the checklist: the counts, telemetry and defaults.
func v2Count(r vm.Readiness, in v2MarshalIn, limits map[string]int, globalCap int) vm.Readiness {
	for _, c := range r.Checks {
		if c.Mark == "ok" {
			r.Ready++
		}
	}
	r.Total = len(r.Checks)
	r.TelemetryOn = in.Probe.TelemetryOn
	// TelemetryAsk: the owner has not been told yet, so the choice is asked.
	r.TelemetryAsk = in.Probed && in.Probe.TelemetryOn && !in.Probe.Told
	r.Defaults = v2Defaults(in, limits, globalCap)
	return r
}

// v2Defaults is the project's defaults as the checklist lists them.
func v2Defaults(in v2MarshalIn, limits map[string]int, globalCap int) [][2]string {
	s := in.Probe.Settings
	if !in.Probe.HasSettings {
		s = marshal.DefaultSettings()
	}
	var rows [][2]string
	if len(limits) > 0 {
		var parts []string
		for _, name := range v2ProviderOrder {
			if (!in.Probed || in.provider(name).Installed) && limits[name] > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", name, limits[name]))
			}
		}
		if len(parts) > 0 && globalCap > 0 {
			parts = append(parts, fmt.Sprintf("total %d", globalCap))
		}
		if len(parts) > 0 {
			rows = append(rows, [2]string{"workers", strings.Join(parts, " · ")})
		}
	}
	var order []string
	for _, p := range app.GetEffectiveFailoverOrder(s) {
		if name := providerWorker(p); in.provider(name).Installed {
			order = append(order, name)
		}
	}
	if len(order) > 0 {
		rows = append(rows, [2]string{"fallback", strings.Join(order, " → ")})
	}
	// Every hand-in is reviewed by a provider other than its worker's.
	rows = append(rows, [2]string{"review", "other provider"})
	approval := "you: architecture"
	switch s.AcceptanceMode {
	case marshal.AcceptUser:
		approval += " · tasks: you"
	case marshal.AcceptMarshalThenUser:
		approval += " · tasks: Marshal, then you"
	case marshal.AcceptMarshal:
		approval += " · tasks: Marshal"
	}
	rows = append(rows, [2]string{"approval", approval})
	return rows
}

// liveBoardLanes are the run's lanes as the Board projects them from the live
// workers: the one source the header, the vitals row and the Run page's
// providers count, so the three never disagree. A task the run still calls
// dispatched whose worker is gone is no live lane.
func (w *Workspace) liveBoardLanes(p *MarshalPanel) []boardmodel.Lane {
	run := p.run
	if run.State == "" {
		run.State = p.State
	}
	b := boardmodel.Project(boardmodel.Snapshot{RunID: p.RunID, Run: run, Workers: w.boardWorkers(p.RunID), Now: boardNow()}, nil)
	return b.Lanes
}

// liveLanesByProvider counts the live lanes (liveLane) per provider.
func liveLanesByProvider(lanes []boardmodel.Lane) map[string]int {
	out := map[string]int{}
	for _, l := range lanes {
		if !liveLane(l) {
			continue
		}
		if prov := providerOf(firstSet(l.Provider, l.Worker)); prov != "" {
			out[prov]++
		}
	}
	return out
}
