package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// The Marshal picker is protocol v2 step 1: once the launch check is ready and
// before the Marshal chat starts, the owner names the model that plans. It
// shows only when the saved choice cannot be used — it is missing, not
// installed, or out of limit — so a returning owner whose provider still has
// quota is never stopped by it. Each candidate shows its live limit (the P3-01
// reader) and whether it is busy; a limit that cannot be read reads
// "limit unknown" (limitUnknown), never a guess.

// pickerState is the launch picker's shared state.
type pickerState struct {
	selectionMu sync.Mutex
	mu          sync.Mutex
	open        bool
	cands       []pickerCand
	sel         int
	reason      string
}

// pickerCand is one signed-in provider as the picker shows it. left is the
// P3-01 smallest-window percent left when known; out is set when it is out of
// limit (0% left, or a running cooldown); busy when a lane is running on it.
// age is the reading's age as vitals shows it ("read 2h ago", readAgo), empty
// while the reading is not over 30 minutes old.
type pickerCand struct {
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
}

// pickerView is a frame's copy of the picker, read under the lock once and
// painted without it.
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

// pickerOpen reports whether the launch picker is waiting for an answer.
func (w *Workspace) pickerOpen() bool {
	w.picker.mu.Lock()
	defer w.picker.mu.Unlock()
	return w.picker.open
}

// noProviderScreen reports whether the launch picker is the "no coding CLI is
// installed" screen: open with no candidate to choose.
func (w *Workspace) noProviderScreen() bool {
	w.picker.mu.Lock()
	defer w.picker.mu.Unlock()
	return w.picker.open && len(w.picker.cands) == 0
}

// pickerPaint copies the picker for one frame.
func (w *Workspace) pickerPaint() pickerView {
	w.picker.mu.Lock()
	defer w.picker.mu.Unlock()
	return pickerView{cands: slices.Clone(w.picker.cands), sel: w.picker.sel, reason: w.picker.reason}
}

// noProviderLines is the screen shown while no coding CLI is installed: what
// is missing, the supported CLIs (with the install command Marshal knows for
// each) and the three keys that work. The names and commands come from the
// provider specs; no command is invented for a CLI that has none.
func noProviderLines() []string {
	lines := []string{
		"No coding CLI is installed.",
		"Marshal plans and runs workers through one. Install one of these (each has its own sign-in):",
	}
	for _, spec := range providerspec.All() {
		hint := "see its own install page"
		if spec.InstallHint != "" {
			hint = spec.InstallHint
		}
		line := fmt.Sprintf("  %-12s %-11s %s", spec.Name, "("+spec.Binary+")", hint)
		lines = append(lines, line)
	}
	return append(lines, "", "[r] check again   [Enter] continue to the Board   [q] quit")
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
// app.MarshalProviders() order, each filled with its P3-01 limit (percent left
// or unavailable, never a guess), whether a lane is busy on it, and whether it
// is out of limit. It reads PATH, the usage store and the provider overview
// once, so callers must never call it on the paint path. P2-04's launch picker
// and P5-02's Marshal picker share it: there is one limit/busy reader.
func (w *Workspace) marshalCandidates(ctx context.Context) []pickerCand {
	return w.candidatesFor(ctx, app.MarshalProviders(), true)
}

// candidatesForDrivers is marshalCandidates over an explicit driver list. The
// Marshal picker (m) passes app.MarshalProviders(); the task-model picker (w,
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
			cands[i].model = w.openCodeModel(ctx)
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

// decideMarshalPicker decides whether the launch picker opens. It returns true
// when it does; the caller then holds the chat-start callbacks until
// confirmPicker releases them. When it returns false, any pending callbacks
// can run.
func (w *Workspace) decideMarshalPicker(ctx context.Context) bool {
	root := w.providerRoot()
	cands := w.marshalCandidates(ctx)
	// An explicit provider choice can arrive while startup probes candidates.
	w.picker.selectionMu.Lock()
	defer w.picker.selectionMu.Unlock()
	saved := loadDefaultProvider(root)
	preferred := firstSet(providerWorker(w.nativeStartupProvider), saved)
	reason := ""
	if preferred != "" {
		i := slices.IndexFunc(cands, func(c pickerCand) bool { return c.provider == preferred })
		switch {
		case i < 0:
			reason = preferred + " is not installed. "
		case cands[i].out:
			reason = preferred + " is " + outFigure(cands[i], time.Now()) + ". "
		case cands[i].readiness != "":
			reason = strings.TrimRight(cands[i].readiness, ". ") + ". "
		default:
			if preferred != saved {
				_ = w.savePlannerProvider(root, preferred)
			}
			w.closePicker()
			return false
		}
	}
	if len(cands) == 0 {
		if editionExtreme && w.launch.openBoardAfterSetup {
			w.closePicker()
			w.dropLaunchPending()
			return false
		}
		// Nothing is installed: no provider is named, whatever the saved or
		// startup one was; the screen says what to install.
		w.openPicker(nil, 0, "")
		return true
	}
	if preferred != "" {
		// A replacement always takes a deliberate selection.
		w.openPicker(cands, -1, reason)
		return true
	}
	if len(cands) == 1 && !cands[0].out && cands[0].readiness == "" {
		_ = w.savePlannerProvider(root, cands[0].provider)
		w.closePicker()
		return false
	}
	w.openPicker(cands, preselectPicker(cands), "")
	return true
}

// preselectPicker suggests a first planner by quota, falling back to the
// first usable candidate.
func preselectPicker(cands []pickerCand) int {
	best := -1
	for i, c := range cands {
		if c.known && !c.out && c.readiness == "" && (best < 0 || c.left > cands[best].left) {
			best = i
		}
	}
	if best >= 0 {
		return best
	}
	for i, c := range cands {
		if !c.out && c.readiness == "" {
			return i
		}
	}
	return 0
}

func (w *Workspace) openPicker(cands []pickerCand, sel int, reason string) {
	w.picker.mu.Lock()
	w.picker.open, w.picker.cands, w.picker.sel, w.picker.reason = true, cands, sel, reason
	w.picker.mu.Unlock()
	w.requestRepaint()
}

func (w *Workspace) closePicker() bool {
	w.picker.mu.Lock()
	open := w.picker.open
	w.picker.open, w.picker.cands, w.picker.reason, w.picker.sel = false, nil, "", 0
	w.picker.mu.Unlock()
	if open {
		// The "Who plans?" line must leave the screen as soon as the picker
		// closes, whichever path chose the planner (the saved or startup one,
		// a single usable provider, a re-check), not at some later paint.
		w.requestRepaint()
	}
	return open
}

// movePicker moves the selection and wraps around the ends.
func (w *Workspace) movePicker(delta int) {
	w.picker.mu.Lock()
	if n := len(w.picker.cands); n > 0 {
		if w.picker.sel < 0 {
			w.picker.sel = 0
			if delta < 0 {
				w.picker.sel = n - 1
			}
		} else {
			w.picker.sel = ((w.picker.sel+delta)%n + n) % n
		}
	}
	w.picker.mu.Unlock()
	w.requestRepaint()
}

// handlePickerKey answers the launch picker. Enter confirms the selection, the
// arrows move it, 1..n select the nth candidate (a digit Marshal makes
// itself confirms it at once), r re-checks availability, Esc leaves the
// selection as it is, and q falls through to
// the global quit. The Board's other single keys are swallowed (the picker must
// be answered); function keys and Ctrl chords go on to the global keys.
func (w *Workspace) handlePickerKey(ev KeyEvent) bool {
	w.picker.mu.Lock()
	open, n, sel := w.picker.open, len(w.picker.cands), w.picker.sel
	w.picker.mu.Unlock()
	if !open {
		return false
	}
	switch {
	case ev.Type == KeyRune && ev.Rune == 'q':
		// q asks before quitting even while the picker waits.
		w.requestQuitKey(context.Background(), ev)
		return true
	case ev.Type == KeyRune && ev.Rune == 'r':
		w.closePicker()
		w.retryLaunchCheck()
		return true
	case n == 0 && ev.Type == KeyEnter:
		// The install screen's Enter goes on to the Board without a Marshal
		// chat: there is no provider to start it on.
		w.closePicker()
		w.dropLaunchPending()
		w.requestRepaint()
		return true
	case n == 0:
		// The install screen takes only r, Enter and q among the keys.
		return ev.Type == KeyRune || ev.Type == KeyEsc
	case ev.Type == KeyEnter:
		w.confirmPicker(sel)
		return true
	case ev.Type == KeyUp || ev.Type == KeyLeft:
		w.movePicker(-1)
		return true
	case ev.Type == KeyDown || ev.Type == KeyRight:
		w.movePicker(1)
		return true
	case ev.Type == KeyRune && ev.Rune >= '1' && ev.Rune <= '9':
		if i := int(ev.Rune - '1'); i < n {
			if !ev.At.IsZero() {
				// A digit read from the terminal only selects its row:
				// Enter confirms, so "2 ta" typed here chooses nothing.
				w.picker.mu.Lock()
				w.picker.sel = i
				w.picker.mu.Unlock()
				w.requestRepaint()
				return true
			}
			w.confirmPicker(i)
		}
		return true
	}
	// Esc and the Board's other single keys keep the picker open: it must be
	// answered. Global keys (function keys, Ctrl chords) go on as usual.
	return ev.Type == KeyRune || ev.Type == KeyEsc
}

// confirmPicker settles the picker on the ith candidate: it saves the choice,
// records it in Activity, closes the picker and releases the held chat-start.
// An out-of-limit candidate cannot be kept, so it does nothing.
func (w *Workspace) confirmPicker(i int) {
	w.picker.selectionMu.Lock()
	w.picker.mu.Lock()
	if !w.picker.open || i < 0 || i >= len(w.picker.cands) {
		w.picker.mu.Unlock()
		w.picker.selectionMu.Unlock()
		return
	}
	if c := w.picker.cands[i]; c.out || c.readiness != "" {
		w.picker.sel = i
		if c.out {
			w.picker.reason = pickerRefusal(c, time.Now())
		} else {
			w.picker.reason = strings.TrimRight(c.readiness, ". ") + ". Pick another. "
		}
		w.picker.mu.Unlock()
		w.picker.selectionMu.Unlock()
		w.requestRepaint()
		return
	}
	p := w.picker.cands[i].provider
	w.picker.open, w.picker.cands, w.picker.reason, w.picker.sel = false, nil, "", 0
	w.picker.mu.Unlock()

	err := w.savePlannerProvider(w.providerRoot(), p)
	w.picker.selectionMu.Unlock()
	if err != nil {
		w.logTUIError("save the Marshal model", err)
		w.RecordActivity("The Marshal model was not saved. The details are in .marshal/logs/tui-errors.log.")
	}
	name := neutralProviderNames[canonicalNeutralProvider(p)]
	if name == "" {
		name = p
	}
	answer := name + " is the Marshal for this project."
	if p == "opencode" {
		answer += plannerModelSelectionNote(p, w.openCodeModel(w.workers.context()))
	}
	w.RecordActivity(answer)
	w.requestRepaint()
	w.releaseLaunchPending()
}

// pickerGlyph is a provider's one glyph (the same as everywhere else), or ""
// without unicode.
func (v boardVisual) pickerGlyph(provider string) string {
	if !v.unicode() {
		return ""
	}
	return providerGlyph(provider, true)
}

// paintPicker paints the launch picker in the Board's body, with the Board's
// header and footer around it, as the first-use card is painted.
func (w *Workspace) paintPicker(l layout.Layout, th *Theme, v boardVisual) []string {
	out := make([]string, l.Rows)
	place := func(id layout.PaneID) {
		if p, ok := l.Pane(id); ok {
			lines := v.render(p)
			for i := 0; i < p.Rect.H && i < len(lines); i++ {
				out[p.Rect.Y+i] = PadCell(lines[i], l.Cols)
			}
		}
	}
	// The vitals row stays on top of this screen too (when the tmux status
	// line carries it, the layout has no vitals pane and nothing is placed).
	place(layout.Vitals)
	place(layout.Header)
	place(layout.Footer)
	body := l.Body
	if body.H <= 0 {
		return out
	}
	rows := v.pickerBody(body.W, body.H, body.Y)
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

// pickerBody is the picker's lines for a body w cells wide and h rows high
// whose first row is frame row y (for the click regions).
func (v boardVisual) pickerBody(w, h, y int) []string {
	var out []string
	add := func(s string) { out = append(out, PadCell(s, w)) }
	if v.chooseWorkMode {
		out = v.homeLines("Work mode", workModePrompt, w, "waiting", 3)
	}
	p := v.pick
	if len(p.cands) == 0 {
		for i, line := range noProviderLines() {
			wrapped := []string{line}
			if VisibleLen(line) > w {
				// Only a line too wide is re-flowed; the others keep the
				// columns of the list.
				wrapped = wrapWords(line, w)
			}
			for _, part := range wrapped {
				if i == 0 {
					part = v.bold(part)
				}
				add(part)
			}
		}
		return out[:min(len(out), h)]
	}

	// The first line: any "<saved> is out of limit" note, the question, and one
	// coloured entry per candidate. Each entry's cells are a click region that
	// picks-and-confirms it.
	line := p.reason + "Who plans?  "
	x := VisibleLen(line)
	var modelNotes []string
	for i, c := range p.cands {
		if i > 0 {
			line += " · "
			x += 3
		}
		var figure, colour, display string
		if c.provider == "agy" {
			display = v.pickerQuotaFigure(c.provider)
		} else if !c.known && !c.out && c.readiness == "" {
			// A row the open-time read missed shows the top bar's current
			// figure, never "limit unknown" beside it.
			if d := v.pickerQuotaFigure(c.provider); d != limitUnknown && !strings.HasSuffix(d, "unknown") {
				display = d
			}
		}
		switch {
		case c.out:
			figure = outFigure(c, v.now)
			colour = "failed"
		case c.readiness != "":
			figure = c.readiness
			colour = "failed"
		case c.provider == "opencode":
			figure = usage.LimitsNotReported
		case display != "":
			figure = display
			if strings.Contains(display, "~") {
				colour = "dim"
			}
		case !c.known && c.offer != "":
			figure = c.offer
		case !c.known:
			figure = limitUnknown
		default:
			figure = pickerFigure(c)
			if c.age != "" {
				colour = "dim"
			}
		}
		entry := ""
		if g := v.pickerGlyph(c.provider); g != "" {
			entry = g + " "
		}
		entry += c.provider + " " + figure
		if note := openCodeModelNote(c); c.model != "" {
			entry += note
		} else if note != "" {
			// How to choose a model is words and a command: it gets rows of
			// its own under the list, wrapped, never cut.
			modelNotes = append(modelNotes, c.provider+" "+strings.TrimPrefix(note, " · "))
		}
		if c.busy {
			entry += " busy"
		}
		n := VisibleLen(entry)
		if colour != "" {
			entry = v.fg(colour, entry)
		}
		if i == p.sel {
			entry = v.bg("sel", entry)
		}
		if len(out) < h {
			v.hit(boardHit{row: y + len(out), x0: x, x1: x + n, kind: hitPicker, id: strconv.Itoa(i)})
		}
		line += entry
		x += n
	}
	add(line)
	for _, n := range modelNotes {
		for _, part := range wrapWords(n, max(1, w-1)) {
			add(v.fg("dim", part))
		}
	}

	// The keys line names the provider Enter keeps and how to change it.
	sel := ""
	if p.sel >= 0 && p.sel < len(p.cands) {
		sel = p.cands[p.sel].provider
	}
	arrows := "↑↓"
	if !v.unicode() {
		arrows = "Up/Down"
	}
	verb := "keep"
	if p.reason != "" {
		verb = "choose"
	}
	keys := fmt.Sprintf("[Enter] %s %s · [%s] or click to change · [1-%d] pick", verb, sel, arrows, len(p.cands))
	if sel == "" {
		keys = fmt.Sprintf("[%s] choose, then [Enter] · [1-%d] or click to pick · [r] recheck", arrows, len(p.cands))
	} else if c := p.cands[p.sel]; c.out || c.readiness != "" {
		// Enter cannot keep a provider that is out of limit: the line never
		// promises it.
		keys = fmt.Sprintf("%s cannot be chosen now · [%s] or click to change · [1-%d] pick", sel, arrows, len(p.cands))
	}
	add(v.fg("dim", keys))
	return out[:min(len(out), h)]
}

// pickerQuotaFigure shows the same displayed limit as the vitals row.
func (v boardVisual) pickerQuotaFigure(provider string) string {
	q, found := v.vitalsQuota(provider)
	if !found || !v.vitals.read {
		return ""
	}
	if win, known := vitalsLimit(q, v.now); known {
		fig, _, _ := limitFigure(q, v.now)
		left, _, _ := strings.Cut(fig, " ·")
		return cleanBoard(windowName(win.Label)) + " " + left
	}
	if len(q.Offer) > 0 && q.Reason != usage.ReasonDisabled {
		offer, _, _ := offerText(q)
		return offer
	}
	return limitUnknown
}

// pickerFigure is a known, choosable candidate's limit as both pickers show
// it: "32% left", dated as vitals dates it when old ("· read 2h ago"), and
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
// question follows it on the launch picker's first line.
func pickerRefusal(c pickerCand, now time.Time) string {
	return marshalDisplayName(c.provider) + " cannot be chosen: " + outFigure(c, now) + ". Pick another. "
}

// openCodeModelNote is the OpenCode row's model in both pickers: the model it
// runs, or how to choose one when none is known. Other rows have none.
func openCodeModelNote(c pickerCand) string {
	if c.provider != "opencode" {
		return ""
	}
	if c.model != "" {
		return " · " + c.model
	}
	return " · uses OpenCode’s default (/model select opencode <model>)"
}

func plannerModelSelectionNote(provider, model string) string {
	if providerWorker(provider) == "opencode" && model == "" {
		return " No OpenCode model is selected. OpenCode will use its own default. Choose a model with /model select opencode <model>."
	}
	return ""
}
