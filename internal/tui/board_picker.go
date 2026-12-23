package tui

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/project"
	"slices"
	"strings"
	"sync"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// The launch check keeps a saved or explicit choice. A sole working engine
// can start immediately. Between installed planners, or with an unchecked
// engine, the Console asks the owner (planner_choice.go). A provider can
// plan when it is installed, switched on in the project's settings, signed in
// and not out of limit. Only when none can does the launch screen open; it is
// then the first-run sign-in screen (firstRunLines) with nothing to choose.
// The owner changes the planner later with /marshal model or the m picker.
// Each candidate carries its live limit (the P3-01 reader); a limit that
// cannot be read reads "limit unknown" (limitUnknown), never a guess.

// pickerState is the launch screen's shared state.
type pickerState struct {
	selectionMu sync.Mutex
	mu          sync.Mutex
	open        bool
	cands       []pickerCand
	sel         int
	reason      string
	// paintedAt is when the open screen was first drawn; zero before that.
	paintedAt time.Time
}

// pickerCand is one installed provider as the pickers show it. left is the
// P3-01 smallest-window percent left when known; out is set when it is out of
// limit (0% left, or a running cooldown); busy when a lane is running on it.
// age is the reading's age as vitals shows it ("read 2h ago", readAgo), empty
// while the reading is not over 30 minutes old.
type pickerCand struct {
	confirmed bool // current evidence that this engine works
	provider  string
	readiness string
	left      int
	known     bool
	out       bool
	busy      bool
	until     time.Time
	age       string
	// dated is set on a reading at 0% left that is old (usage.FreshFor or
	// more): the limit may have reset since, so it is shown with "may be out
	// of date" and can still be chosen rather than blocking the provider.
	dated bool
	// offer is, for a provider that reports model families instead of
	// figures (agy), the short family summary shown in place of a figure.
	offer string
	// family is, for a provider whose limits are per model family (agy),
	// the family the figure is for ("Gemini"); "" otherwise.
	family string
	// model is, for OpenCode (which reports no model of its own), the model
	// it would run: the owner's choice, MARSHAL_OPENCODE_MODEL or its last
	// check; "" when none is known.
	model string
	// disabled is set when the project's settings switch the provider off:
	// work is never moved to it.
	disabled bool
	// failed is what its check for the Marshal's work said, for a person.
	failed string
}

// canPlan reports whether the provider can be the Marshal now: switched on,
// not out of limit and with no sign-in blocker observed.
func (c pickerCand) canPlan() bool {
	return providerspec.CanBeMarshal(c.provider) && !c.disabled && !c.out && c.readiness == ""
}

// pickerView is a frame's copy of the launch screen, read under the lock once
// and painted without it.
type pickerView struct {
	cands  []pickerCand
	sel    int
	reason string
}

// providerLeft is the one reader of a P3-01 quota the picker and P2-14 share:
// the smallest-window percent left as an integer, whether it is known, and when
// it resets. It parses no provider file itself; the provider quota readers did that.
func providerLeft(q usage.Quota, now time.Time) (left int, known bool, reset time.Time) {
	win, ok := q.BindingAt(now)
	if !ok {
		return 0, false, time.Time{}
	}
	return usageLeft(win), true, win.ResetsAt
}

// pickerOpen reports whether the launch screen is waiting for an answer.
func (w *Workspace) pickerOpen() bool {
	w.picker.mu.Lock()
	defer w.picker.mu.Unlock()
	return w.picker.open
}

// noProviderScreen reports whether the launch screen is open. It opens only
// when no provider can plan, so it is always the sign-in screen: there is
// nothing to choose, only sign in or install, check again, go on or quit.
func (w *Workspace) noProviderScreen() bool {
	w.picker.mu.Lock()
	defer w.picker.mu.Unlock()
	return w.picker.open
}

// pickerSeen reports whether ev was pressed with the launch screen already
// drawn. A key Marshal made itself (a click's key) always is.
func (w *Workspace) pickerSeen(ev KeyEvent) bool {
	w.picker.mu.Lock()
	defer w.picker.mu.Unlock()
	return ev.At.IsZero() || !w.picker.paintedAt.IsZero() && ev.At.After(w.picker.paintedAt)
}

// pickerPaint copies the launch screen for one frame.
func (w *Workspace) pickerPaint() pickerView {
	w.picker.mu.Lock()
	defer w.picker.mu.Unlock()
	return pickerView{cands: slices.Clone(w.picker.cands), sel: w.picker.sel, reason: w.picker.reason}
}

// firstRunRow is one provider's row of the first-run screen: its name and its
// sign-in state with how to fix it (vm.Worker.FirstRun, the one text the Web
// prints too).
type firstRunRow struct {
	provider, text string
}

// firstRunRowsOf is one row per provider of the Workers pane, installed or
// not.
func firstRunRowsOf(workers []vm.Worker) []firstRunRow {
	rows := make([]firstRunRow, 0, len(workers))
	for _, wk := range workers {
		rows = append(rows, firstRunRow{provider: wk.Provider, text: firstRunText(wk)})
	}
	return rows
}

// firstRunText is a worker's first-run words, derived from its flags when the
// collector did not set them.
func firstRunText(wk vm.Worker) string {
	if wk.FirstRun != "" {
		return wk.FirstRun
	}
	switch {
	case !wk.Installed:
		return "not installed"
	case wk.SignedIn:
		return "signed in"
	}
	return "installed · checked when a plan first uses it"
}

// firstRunView is what the launch screen reads of the Board for its first-run
// parts.
type firstRunView struct {
	rows   []firstRunRow
	ask    bool
	signIn string // the provider g signs in to, "" for none
	failed string // what stopped the last try, "" for nothing
}

// firstRunAsking is whether the first-run screen still waits on the usage
// counts question. Nothing is sent before it is answered.
func firstRunAsking(b vm.Board) bool { return b.Ready.TelemetryAsk }

// firstRunOpen is the one condition both surfaces show the first-run screen
// under: the project's first work-mode question is open, or the usage counts
// question is open with no run yet.
func firstRunOpen(b vm.Board) bool {
	return b.Top.ChooseWorkMode || b.Ready.TelemetryAsk && b.Top.Run == ""
}

// firstRunUsageLine is the usage-counts question as the sign-in screen and the
// Console ask it; Home asks it on its own From-you line.
const firstRunUsageLine = "Anonymous usage counts are on (docs/telemetry.md). Nothing is sent until you answer: [y] keep them on · [t] turn them off"

// firstRunLines is one row per provider: its name, then its sign-in state and
// how to sign in or install.
func (v boardVisual) firstRunLines(rows []firstRunRow, cols int) []string {
	var out []string
	for _, r := range rows {
		tone := "waiting"
		switch {
		case r.text == "checking":
			tone = "dim"
		case strings.HasPrefix(r.text, "signed in") && !strings.Contains(r.text, "at its limit"):
			tone = ""
		}
		out = append(out, v.homeLines(r.provider, r.text, cols, tone, 2)...)
	}
	return out
}

// readUsageNow reads every provider's quota, through the test reader when one
// is set (as the header does), so the picker never touches a provider file on
// the paint path or in a test.
func (w *Workspace) readUsageNow(now time.Time) []usage.Quota {
	w.usage.mu.Lock()
	read := w.usage.readFn
	w.usage.mu.Unlock()
	if read == nil {
		read = w.readUsage
	}
	return read(now)
}

// marshalCandidates builds one pickerCand per installed Marshal provider, in
// app.PlannerProviders() order, each filled with its P3-01 limit (percent left
// or unavailable, never a guess), whether a lane is busy on it, and whether it
// is out of limit. It reads PATH, the usage store and the provider overview
// once, so callers must never call it on the paint path. The launch check and
// the Marshal picker (m) share it: there is one limit/busy reader.
func (w *Workspace) marshalCandidates(ctx context.Context) []pickerCand {
	return w.candidatesFor(ctx, app.PlannerProviders(), true)
}

// candidatesForDrivers is marshalCandidates over an explicit driver list. The
// Marshal picker (m) passes app.PlannerProviders(); the task-model picker (w,
// board_task_model.go) passes the four worker drivers, so neither copies the
// one limit/busy reader. providers is the row order; a provider not installed
// is left out (P2-04's candidate rule).
func (w *Workspace) candidatesForDrivers(ctx context.Context, providers []string) []pickerCand {
	return w.candidatesFor(ctx, providers, false)
}

// candidatesFor is candidatesForDrivers judging each provider on the model it
// would run in the role: the Marshal's chat model when forMarshal (agy:
// Gemini 4 Neon, marshalChatModelID), else the model its workers run. A
// provider whose limits are per model family (agy) is then out only when
// that family is spent, as dispatch and the readiness check judge it.
func (w *Workspace) candidatesFor(ctx context.Context, providers []string, forMarshal bool) []pickerCand {
	installed := installedNeutralProviders(ctx)
	var cands []pickerCand
	for _, p := range providers {
		if slices.Contains(installed, p) {
			cands = append(cands, pickerCand{provider: p})
		}
	}
	if len(cands) == 0 {
		return nil
	}
	now := time.Now()
	// The overview carries busy (active lanes) and a running cooldown; a read
	// that fails or is slow leaves every candidate not busy and not limited.
	overview := map[string]viewdata.ProviderStatus{}
	if src := w.providerSrc(); src != nil {
		octx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if ps, err := src.ProviderOverview(octx); err == nil {
			for _, p := range ps {
				overview[providerWorker(p.Provider)] = p
			}
		}
		cancel()
	}
	quotas := map[string]usage.Quota{}
	reading := w.readUsageNow(now)
	// The vitals row shows this same reading at once, so it never says
	// "limit unknown" beside a picker that just showed the figure.
	w.storeUsage(reading)
	for _, q := range usage.DispatchQuotas(reading) {
		quotas[q.Provider] = q
	}
	in := w.v2MarshalInput(now)
	for i := range cands {
		p := cands[i].provider
		// The model this row would run: a provider-wide cooldown (from a
		// run on another family) does not mark the row out while a current
		// reading, taken after it, shows room in that model's family
		// (usage.FamilyRoomAfter, the rule readiness uses too).
		modelID := in.workerModelID(p)
		if m := marshalChatModelID(p); forMarshal && m != "" {
			modelID = m
		}
		if q, ok := quotas[p]; ok {
			left, known, reset := modelLeft(q, modelID, now)
			cands[i].left, cands[i].known, cands[i].until = left, known, reset
			cands[i].family = familyOf(q, modelID)
			if cands[i].family == "" {
				// The top bar's own read (vitalsLimit), so the picker never
				// says "limit unknown" or ranks a lower figure beside a bar
				// that shows the provider's limit. Dispatch keeps its own
				// binding rule; this is only what is shown and ranked.
				if win, ok := vitalsLimit(providerRowQuota(q, modelID), now); ok {
					cands[i].left, cands[i].known, cands[i].until = usageLeft(win), true, win.ResetsAt
				}
			}
			if len(q.Offer) > 0 {
				cands[i].offer, _, _ = offerText(q)
				// Every family spent: nothing can run on it now.
				cands[i].out = q.OfferedNone()
				// With no figures, the offer is all there is: the Marshal's
				// own family not offered means the Marshal cannot run.
				if forMarshal && !known && marshalChatModelID(p) != "" {
					if offered, listed := q.FamilyOffered(modelID); listed && !offered {
						cands[i].out = true
					}
				}
			}
			// The same age mark vitals shows for this reading, so the
			// picker and vitals never look different for it.
			if cands[i].known {
				cands[i].age = readAgo(q, now)
			}
			// Only a current reading blocks. An old one at 0% may predate a
			// reset the provider has not written yet, so it stays choosable.
			if cands[i].known && cands[i].left == 0 {
				if q.Stale {
					cands[i].dated = true
				} else {
					cands[i].out = true
				}
			}
		}
		if p == "opencode" {
			if forMarshal && w.runtime != nil {
				cands[i].model = w.runtime.ExplicitOpenCodeModel(ctx)
			} else {
				cands[i].model = w.openCodeModel(ctx)
			}
		}
		if st, ok := overview[p]; ok {
			cands[i].busy = st.ActiveLanes > 0
			if providerState(st, now) == "limit" && !usage.FamilyRoomAfter(quotas[p], modelID, st.LastLimitAt, now) {
				cands[i].out = true
				if cands[i].family != "" {
					// The cooldown is the provider's, not the family's,
					// and so is its reset.
					cands[i].family, cands[i].until = "", st.LimitUntil
				} else if cands[i].until.IsZero() {
					cands[i].until = st.LimitUntil
				}
			}
		}
	}
	// Every candidate was just found on PATH, whatever the last probe said.
	found := map[string]bool{}
	for name, ok := range in.Probe.Installed {
		found[name] = ok
	}
	if !in.Probed {
		for name, ok := range in.Installed {
			found[name] = ok
		}
	}
	for _, c := range cands {
		found[c.provider] = true
	}
	in.Probe.Installed, in.Installed = found, found
	for i := range cands {
		in.Probe.Lead = cands[i].provider
		in.Chat = v2Chat{}
		cands[i].readiness = pickerReadiness(in)
		cands[i].confirmed = in.marshalSide(cands[i].provider).SignedIn || cands[i].known && !quotas[cands[i].provider].Stale
	}
	return cands
}

// modelLeft is providerLeft for the windows that limit modelID (the rule
// dispatch applies, modelBinding): a spent family the role does not run does
// not make the provider out.
func modelLeft(q usage.Quota, modelID string, now time.Time) (left int, known bool, reset time.Time) {
	win, ok := modelBinding(q, modelID, now)
	if !ok {
		return 0, false, time.Time{}
	}
	return usageLeft(win), true, win.ResetsAt
}

// familyOf names the model family whose windows decide modelID ("Gemini"),
// for a provider whose limits are per family; "" otherwise.
func familyOf(q usage.Quota, modelID string) string {
	win, ok := q.ModelBinding(modelID)
	if !ok {
		return ""
	}
	family, _ := usage.SplitLabel(win.Label)
	return family
}

// plannerRank is the order the Marshal's provider is chosen in when nobody
// chose one: the shared order every surface picks by, then the rest of
// providers in their own order.
func plannerRank(providers []string) []string {
	out := make([]string, 0, len(providers)+2)
	for _, p := range app.MarshalPickOrder() {
		if slices.Contains(providers, p) {
			out = append(out, p)
		}
	}
	for _, p := range providers {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// autoPlanner is the provider that plans when Marshal has to take one: the
// saved or startup choice while it can plan, otherwise the first candidate that
// can in plannerRank. "" when none can.
func autoPlanner(cands []pickerCand, preferred string) string {
	if i := slices.IndexFunc(cands, func(c pickerCand) bool { return c.provider == preferred }); i >= 0 && cands[i].canPlan() {
		return preferred
	}
	if ready := readyPlanners(cands); len(ready) > 0 {
		return ready[0]
	}
	return ""
}

// plannerSettings is the project's settings as far as the launch check needs
// them (which providers are switched off); the defaults when none are saved or
// they cannot be read.
func (w *Workspace) plannerSettings(ctx context.Context) marshal.Settings {
	rec, err := w.marshalOwnRecord(ctx)
	if err != nil {
		return marshal.DefaultSettings()
	}
	return rec.Value
}

// plannerCandidates is the installed engines that could plan, each with what
// stops it, and the reasons a model could not be chosen.
func (w *Workspace) plannerCandidates(ctx context.Context) (cands []pickerCand, modelWaits []string) {
	cands = w.marshalCandidates(ctx)
	settings := w.plannerSettings(ctx)
	for i := range cands {
		cands[i].disabled = !settings.ProviderEnabled(cands[i].provider)
	}
	// Choosing between installed engines needs no model call or permission prompt.
	if len(cands) > 1 && project.SavedPlanner(w.providerRoot()) == "" && w.nativeStartupProvider == "" {
		return cands, nil
	}
	if w.runtime != nil {
		selectModel := w.runtime.RoleModelSweep("planner")
		if quotas, ok := w.usageQuotas(); ok {
			ctx = app.WithLimitReadings(ctx, quotas)
		}
		for i := range cands {
			candidate := &cands[i]
			if candidate.disabled || candidate.out || candidate.readiness != "" {
				continue
			}
			provider := candidate.provider
			explicit := w.ownerMarshalModel(ctx, provider)
			id, err := selectModel(ctx, provider, explicit, marshalDefaultModels[provider])
			if err != nil {
				candidate.readiness, candidate.failed = err.Error(), app.RoleCheckDetail(err)
				modelWaits = append(modelWaits, err.Error())
			} else {
				candidate.model = id
				candidate.confirmed = true
			}
		}
	}
	return cands, modelWaits
}

// plannersOnce reads the candidates of the automatic pick at most once, on the
// first question.
func (w *Workspace) plannersOnce(ctx context.Context) func() []pickerCand {
	return sync.OnceValue(func() []pickerCand {
		cands, _ := w.plannerCandidates(ctx)
		return cands
	})
}

// choosePlannerNow makes the launch check's own choice for an engine that was
// installed or signed in later. It never opens the launch screen over the
// Board: with no engine that can plan, the Board keeps saying what to do. A
// launch screen still open closes once an engine can plan, and the start goes
// on as if the first check had found it.
func (w *Workspace) choosePlannerNow(ctx context.Context) {
	defer func() {
		w.v2m.mu.Lock()
		w.v2m.choosing, w.v2m.quietChoice = false, false
		w.v2m.mu.Unlock()
		w.requestRepaint()
	}()
	root := w.providerRoot()
	cands, _ := w.tryPlanners(ctx)
	if w.saveFoundPlanner(ctx, root, cands) && w.closePicker() {
		w.releaseLaunchPending()
	}
}

// saveFoundPlanner saves the one engine that can plan, unless the owner chose
// one meanwhile, and leaves the choice between several to the owner. It reports
// whether the start can go on: an engine is saved or the owner is asked.
func (w *Workspace) saveFoundPlanner(ctx context.Context, root string, cands []pickerCand) bool {
	w.picker.selectionMu.Lock()
	defer w.picker.selectionMu.Unlock()
	// The owner may have chosen while the candidates were read.
	if ctx.Err() != nil || project.SavedPlanner(root) != "" {
		w.noteSavedPlanner(root)
		return false
	}
	if needsPlannerChoice(cands) {
		w.noteOnlyPlannerLooked(cands)
		w.askPlanner(plannerQuestion{asked: true})
		return true
	}
	p := autoPlanner(cands, "")
	if p == "" {
		return false
	}
	if err := w.savePlannerProvider(root, p); err != nil {
		w.RecordActivity("The Marshal's engine was not saved: " + err.Error())
		return false
	}
	w.sayPlanner(p, cands)
	return true
}

// hostChecksPlanner reports that this window leaves the check of the chosen
// engine to its host, which makes it to open the chat. Only the governed edition
// does: it asks the owner before a check uses the sign-in, and would ask in both.
// The default edition asks nothing, so the start itself says whether the engine
// answers. An engine that is missing, switched off, signed out or at its limit
// opens the launch screen here in both.
func (w *Workspace) hostChecksPlanner(ctx context.Context, root string) bool {
	if editionExtreme || !w.attachedWindow() {
		return false
	}
	saved := project.SavedPlanner(root)
	if asked := providerWorker(w.nativeStartupProvider); saved == "" || providerspec.CanBeMarshal(asked) && asked != saved {
		return false
	}
	settings := w.plannerSettings(ctx)
	return slices.ContainsFunc(w.marshalCandidates(ctx), func(c pickerCand) bool {
		c.disabled = !settings.ProviderEnabled(c.provider)
		return c.provider == saved && c.canPlan()
	})
}

// decideMarshalPicker decides who plans and whether the launch screen opens.
// It returns true when the screen opens (no provider can plan); the caller
// then holds the chat-start callbacks until the owner leaves it. When it
// returns false, any pending callbacks can run. It only writes the provider
// file (savePlannerProvider), never the project's settings: that would end the
// first Auto or Manual question.
func (w *Workspace) decideMarshalPicker(ctx context.Context) bool {
	root := w.providerRoot()
	if w.hostChecksPlanner(ctx, root) {
		w.closePicker()
		return false
	}
	w.awaitPlannerReadings(ctx)
	cands, modelWaits := w.tryPlanners(ctx)
	if ctx.Err() != nil {
		// The window closes: a check cut short says nothing about an engine.
		return true
	}
	// An explicit provider choice can arrive while startup probes candidates.
	w.picker.selectionMu.Lock()
	defer w.picker.selectionMu.Unlock()
	saved := project.SavedPlanner(root)
	preferred := providerWorker(w.nativeStartupProvider)
	if !providerspec.CanBeMarshal(preferred) {
		preferred = saved
	}
	if len(cands) == 0 && editionExtreme && w.launch.openBoardAfterSetup && len(installedNeutralProviders(ctx)) == 0 {
		w.closePicker()
		w.dropLaunchPending()
		return false
	}
	w.askPlanner(plannerQuestion{})
	if preferred == "" && needsPlannerChoice(cands) {
		w.noteOnlyPlannerLooked(cands)
		w.askPlanner(plannerQuestion{asked: true})
		w.closePicker()
		return false
	}
	if p := autoPlanner(cands, preferred); p != "" {
		switch {
		case p == saved:
		case p != preferred && preferred == saved && onlyUnknown(cands, saved):
			// Not known to be signed out: the owner's choice stays, and its
			// first use shows whether it works.
		case preferred != "" && p != preferred:
			// Marshal does not replace the owner's engine by itself.
			why := plannerWhyNot(preferred, cands)
			w.RecordActivity(why + " Choose who is your Marshal now.")
			w.askPlanner(plannerQuestion{asked: true, over: saved, why: why})
		default:
			if err := w.savePlannerProvider(root, p); err != nil {
				w.RecordActivity("The Marshal's engine was not saved: " + err.Error())
			} else if p != preferred {
				w.sayPlanner(p, cands)
			}
		}
		w.closePicker()
		return false
	}
	// A failed model check is not proof that the owner needs to sign in.
	// Keep the conversation and its input available for an installed choice.
	for _, c := range cands {
		if c.provider == saved && !c.disabled && !c.out {
			if c.readiness != "" {
				w.RecordActivity(c.readiness)
			}
			w.closePicker()
			return false
		}
	}
	for _, reason := range modelWaits {
		w.RecordActivity(reason)
	}
	w.openPicker(nil, 0, strings.Join(modelWaits, " "))
	return true
}

func (w *Workspace) openPicker(cands []pickerCand, sel int, reason string) {
	w.picker.mu.Lock()
	w.picker.open, w.picker.cands, w.picker.sel, w.picker.reason = true, cands, sel, reason
	w.picker.paintedAt = time.Time{}
	w.picker.mu.Unlock()
	w.requestRepaint()
}

func (w *Workspace) closePicker() bool {
	w.picker.mu.Lock()
	open := w.picker.open
	w.picker.open, w.picker.cands, w.picker.reason, w.picker.sel = false, nil, "", 0
	w.picker.mu.Unlock()
	if open {
		// The screen must leave as soon as it closes, whichever path took the
		// Marshal on (a re-check, the way on to the Board), not at some later
		// paint.
		w.requestRepaint()
	}
	return open
}

// handlePickerKey answers the launch screen. It has nothing to choose, so it
// takes the keys of the sign-in screen: g signs in to a provider in this
// terminal, r checks again, Enter goes on to the Board without a Marshal chat,
// and q goes to the global quit. y and t answer the usage counts question
// (handleFirstRunKey); the Board's other single keys are swallowed. Function
// keys and Ctrl chords go on to the global keys.
func (w *Workspace) handlePickerKey(ev KeyEvent) bool {
	w.picker.mu.Lock()
	open := w.picker.open
	w.picker.mu.Unlock()
	if !open {
		return false
	}
	switch {
	case ev.Type == KeyRune && ev.Rune == 'q':
		// q asks before quitting even while the screen waits.
		w.requestQuitKey(context.Background(), ev)
		return true
	case ev.Type == KeyRune && ev.Rune == 'g':
		if homeSignIn(w.boardV2()) != "" {
			w.settleKey(ev, w.openSignIn)
		}
		return true
	case ev.Type == KeyRune && ev.Rune == 'r':
		w.closePicker()
		w.retryLaunchCheck()
		return true
	case ev.Type == KeyEnter && !w.pickerSeen(ev):
		// Typed for an earlier screen (the Enter of "y, Enter" at the setup
		// question): it only ends the opening that covers this one.
		w.endOpening()
		w.requestRepaint()
		return true
	case ev.Type == KeyEnter:
		// Enter goes on to the Board without a Marshal chat: there is no
		// provider to start it on.
		w.closePicker()
		w.dropLaunchPending()
		w.requestRepaint()
		return true
	}
	// The screen takes only g, r, y, t, Enter and q among the keys.
	return ev.Type == KeyRune || ev.Type == KeyEsc
}

// handleFirstRunKey answers the usage counts question on the sign-in screen:
// y keeps the counts on, t turns them off, as on Home. It acts only while the
// question is open.
func (w *Workspace) handleFirstRunKey(ev KeyEvent) bool {
	if ev.Type != KeyRune || ev.Rune != 'y' && ev.Rune != 't' {
		return false
	}
	if !firstRunAsking(w.boardV2()) {
		return false
	}
	keep := ev.Rune == 'y'
	w.settleKey(ev, func() { w.chooseTelemetry(context.Background(), keep) })
	return true
}

// pickerGlyph is a provider's one glyph (the same as everywhere else), or ""
// without unicode.
func (v boardVisual) pickerGlyph(provider string) string {
	if !v.unicode() {
		return ""
	}
	return providerGlyph(provider, true)
}

// paintPicker paints the launch screen in the Board's body, with the Board's
// header and footer around it, as the first-use card is painted.
func (w *Workspace) paintPicker(l layout.Layout, th *Theme, v boardVisual) []string {
	w.picker.mu.Lock()
	if w.picker.open && w.picker.paintedAt.IsZero() {
		w.picker.paintedAt = time.Now()
	}
	w.picker.mu.Unlock()
	out := make([]string, l.Rows)
	place := func(id layout.PaneID) {
		if p, ok := l.Pane(id); ok {
			lines := v.render(p)
			for i := 0; i < p.Rect.H && i < len(lines); i++ {
				out[p.Rect.Y+i] = PadCell(lines[i], l.Cols)
			}
		}
	}
	// The vitals row stays on top of this screen too (when the layout has no
	// vitals pane, nothing is placed).
	place(layout.Vitals)
	place(layout.Header)
	body := l.Body
	if body.H <= 0 {
		place(layout.Footer)
		return out
	}
	rows := v.pickerBody(body.W, body.H, body.Y)
	if strings.Contains(StripANSI(strings.Join(rows, "\n")), pickerKeys[len(pickerKeys)-1].text) {
		v.hints = nil // the keys stand under the providers
	}
	if v.quit != "" || v.status != "" || len(v.hints) > 0 || v.footerLead(l.Cols) != "" {
		place(layout.Footer)
	}
	for i := 0; i < body.H; i++ {
		s := ""
		if i < len(rows) {
			s = rows[i]
		}
		out[body.Y+i] = PadCell(s, l.Cols)
	}
	if !v.unicode() {
		copy(out[body.Y:body.Y+body.H], v.ascii(out[body.Y:body.Y+body.H], l.Cols))
	}
	return out
}

// pickerBody is the sign-in screen's lines for a body w cells wide and h rows
// high: the work-mode question while it is open, one row per provider with its
// sign-in state and how to fix it, the usage counts question while it is open,
// and the keys. It is one path with no early return, so no question is left
// out when no coding CLI is installed.
func (v boardVisual) pickerBody(w, h, y int) []string {
	var out []string
	if v.chooseWorkMode {
		out = append(out, v.homeLines("Work mode", v.workModePrompt(), w, "waiting", 3)...)
		out = append(out, "")
	}
	out = append(out, v.homeLines("", "No provider can plan yet.", w, "needs", 1)...)
	if v.first.failed != "" {
		out = append(out, v.homeLines("", v.first.failed, w, "waiting", 3)...)
	}
	out = append(out, v.homeLines("", "For the Marshal, sign in to Claude, Codex or agy. OpenCode is worker only.", w, "dim", 3)...)
	out = append(out, v.firstRunLines(v.first.rows, w)...)
	if v.first.ask {
		out = append(out, "")
		out = append(out, v.homeLines("Usage", firstRunUsageLine, w, "needs", 3)...)
	}
	out = append(out, "")
	keys := ""
	for i, k := range pickerKeys {
		if i > 0 {
			keys += " · "
		}
		keys += k.text
	}
	if v.first.signIn != "" {
		keys = "[g] sign in to " + v.first.signIn + " · " + keys
	}
	if v.first.ask {
		keys = "[y] keep usage counts on · [t] turn them off · " + keys
	}
	parts := wrapWords(keys, max(1, w-2))
	if len(out)+len(parts) < h {
		out = append([]string{""}, out...) // the header stands apart, the mode chosen or not
	}
	for _, part := range parts {
		for _, k := range pickerKeys {
			if at := strings.Index(part, k.text); at >= 0 && len(out) < h {
				x := 1 + VisibleLen(part[:at])
				v.hit(boardHit{row: y + len(out), x0: x, x1: x + VisibleLen(k.text), kind: hitAction, id: k.id})
			}
		}
		out = append(out, " "+v.fg("dim", part))
	}
	for i := range out {
		out[i] = PadCell(out[i], w)
	}
	return out[:min(len(out), h)]
}

// pickerKeys are the keys of the sign-in screen and the actions a click on them
// runs.
var pickerKeys = []struct{ text, id string }{
	{"[r] check again", "picker.recheck"},
	{"[Enter] continue to the Board", "picker.board"},
	{"[q] quit", "picker.quit"},
}

// pickerFigure is a known, choosable candidate's limit as the Marshal picker
// shows it: "32% left", dated as vitals dates it when old ("· read 2h ago"), and
// "may be out of date" on an old 0% reading that does not block.
func pickerFigure(c pickerCand) string {
	figure := fmt.Sprintf("%d%% left", c.left)
	if c.family != "" {
		// agy: the family the Marshal or the worker runs ("Gemini 62% left").
		figure = c.family + " " + figure
	}
	if c.age != "" {
		figure += " · " + c.age
	}
	if c.dated {
		figure += ", may be out of date"
	}
	return figure
}

// pickerReadiness is a candidate's planner blocker when it is an observed
// one (signed out, at a limit). A sign-in not checked yet leaves the limit
// figure in place: the candidate can still be chosen and checked.
func pickerReadiness(in v2MarshalIn) string {
	r := in.readiness()
	if !r.PlannerRunnable && !r.SetupPending {
		return r.Blocker
	}
	return ""
}

// outFigure is an out-of-limit row's figure in both pickers: "out of limit",
// the family it is out for when limits are per family, and when it resets.
func outFigure(c pickerCand, now time.Time) string {
	if c.provider == "opencode" {
		return "temporarily unavailable · " + usage.LimitsNotReported
	}
	figure := "out of limit"
	if c.family != "" {
		figure = c.family + " out of limit"
	}
	if !c.until.IsZero() {
		figure += " until " + resetClock(c.until, now)
	}
	return figure
}

// pickerRefusal is the sentence a picker shows when an out-of-limit row is
// chosen: which provider, why, and what to do, ending in a space so the
// question follows it on the picker's first line.
func pickerRefusal(c pickerCand, now time.Time) string {
	return marshalDisplayName(c.provider) + " cannot be chosen: " + outFigure(c, now) + ". Pick another. "
}

// openCodeModelNote is the OpenCode row's model in the Marshal picker: the model
// it runs, or how to choose one when none is known. Other rows have none.
func openCodeModelNote(c pickerCand) string {
	if c.provider != "opencode" {
		return ""
	}
	if c.model != "" {
		return " · " + c.model
	}
	return " · automatic strong model (/model select opencode <model>)"
}

// installHint is how a provider's CLI is installed, from the provider table.
func installHint(name string) string {
	if spec, ok := providerspec.Lookup(name); ok && spec.InstallHint != "" {
		return spec.InstallHint
	}
	return "see its own install page"
}
