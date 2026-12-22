package tui

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// The first-use Board is what a project with no run shows: the Board's own
// header and footer around one card that says what to do next. A raw
// provider CLI opens on a prompt; the Board opens on the same thing (the
// call to action focuses the chat, and the composer below it reaches the
// chat too), plus what a raw CLI never shows: whether each provider is
// ready, and the three steps from a goal to a running plan.

// firstUseState is the empty Board's own state. installed is read once off
// the paint path; armed is the provider whose verify waits for Enter, busy
// the one being verified.
type firstUseState struct {
	mu          sync.Mutex
	installed   map[string]bool
	armed, busy string
	// needCheck is the provider whose unchecked harness last refused work
	// (app.ProviderNotCheckedError). Nothing sets it any more: Home offers no
	// check; MARSHAL checks a provider when a plan first uses it.
	needCheck string
}

// firstUseProviders are the providers the card always lists, in the
// header's order, with the executable each one runs.
var firstUseProviders = []struct{ name, binary string }{
	{"codex", "codex"}, {"claude", "claude"}, {"agy", "agy"}, {"opencode", "opencode"},
}

// lookPath is the executable lookup the card uses; tests replace it.
var (
	execLookPath = exec.LookPath
	lookPath     = execLookPath
)

// loadFirstUse reads, once, what the first-use card shows about providers:
// which are installed and the store's verification overview.
func (w *Workspace) loadFirstUse(ctx context.Context) {
	installed := map[string]bool{}
	for i, p := range firstUseProviders {
		_, err := lookPath(p.binary)
		installed[p.name] = err == nil
		w.noteLaunchCount("providers", i+1, len(firstUseProviders))
	}
	w.firstUse.mu.Lock()
	w.firstUse.installed = installed
	w.firstUse.mu.Unlock()
	w.prov.mu.Lock()
	read := w.prov.snap.At.IsZero()
	w.prov.mu.Unlock()
	if read && ctx.Err() == nil {
		w.refreshProviders(ctx)
	}
	w.requestRepaint()
}

// installedProviders is a copy of which providers have an executable on this
// machine, as loadFirstUse found them; nil before it has run.
func (w *Workspace) installedProviders() map[string]bool {
	w.firstUse.mu.Lock()
	defer w.firstUse.mu.Unlock()
	if w.firstUse.installed == nil {
		return nil
	}
	out := make(map[string]bool, len(w.firstUse.installed))
	for k, v := range w.firstUse.installed {
		out[k] = v
	}
	return out
}

// providerChip is one provider as the card shows it.
type providerChip struct {
	name  string
	state string // verified, in use, unverified, limited, not installed, checking, verifying
	model string
	until time.Time
}

// firstUseChips is the card's providers: the four it always lists, then
// any other the store knows, each with its readiness.
func (w *Workspace) firstUseChips(now time.Time) []providerChip {
	m := w.prov.paint()
	w.firstUse.mu.Lock()
	installed, busy := w.firstUse.installed, w.firstUse.busy
	w.firstUse.mu.Unlock()
	known := map[string]viewdata.ProviderStatus{}
	var extra []string
	for _, p := range m.Snap.Providers {
		name := providerWorker(p.Provider)
		known[name] = p
		if !slices.ContainsFunc(firstUseProviders, func(f struct{ name, binary string }) bool { return f.name == name }) {
			extra = append(extra, name)
		}
	}
	names := make([]string, 0, len(firstUseProviders)+len(extra))
	for _, p := range firstUseProviders {
		names = append(names, p.name)
	}
	names = append(names, extra...)
	chips := make([]providerChip, 0, len(names))
	// A live Marshal session proves its provider works: it is in use, never
	// "unverified" (board v2 U5).
	chat := w.v2LiveChat()
	for _, name := range names {
		c := providerChip{name: name}
		p, ok := known[name]
		switch {
		case busy == name:
			c.state = "verifying"
		case ok && providerState(p, now) == "limit":
			c.state, c.until = "limited", p.LimitUntil
		case ok && providerState(p, now) == "ready":
			c.state = "verified"
		case installed != nil && !installed[name] && !ok:
			c.state = "not installed"
		case chat.Live && chat.Provider == name:
			c.state = "in use"
		case !m.Snap.Loaded && m.Snap.Err == "":
			c.state = "checking"
		default:
			c.state = "unverified"
		}
		if ok {
			c.model = p.Model
		}
		chips = append(chips, c)
	}
	return chips
}

// armFirstUseVerify arms the verify of provider: Enter runs it, any other
// key cancels. The probe calls the model, so it is never one key alone.
func (w *Workspace) armFirstUseVerify(provider string) {
	if provider == "" {
		w.memoryAnswer("Every installed provider is verified or busy; 4 opens Providers.", false)
		return
	}
	for _, c := range w.firstUseChips(time.Now()) {
		if c.name != provider {
			continue
		}
		switch c.state {
		case "not installed":
			w.memoryAnswer(provider+" is not installed: put its CLI on PATH.", false)
			return
		case "limited":
			w.memoryAnswer(fmt.Sprintf("%s is in a limit window until %s; verify would fail.", provider, providerUntil(c.until, time.Now())), false)
			return
		case "verifying":
			return
		}
	}
	w.firstUse.mu.Lock()
	w.firstUse.armed = provider
	w.firstUse.mu.Unlock()
}

// firstUseArmed is the provider whose verify waits for Enter.
func (w *Workspace) firstUseArmed() string {
	w.firstUse.mu.Lock()
	defer w.firstUse.mu.Unlock()
	return w.firstUse.armed
}

type retryMarshalChatKey struct{}

// ensureMarshalChat opens the planner through the same launch path as the
// command while keeping the Board visible until the caller requests focus.
func (w *Workspace) ensureMarshalChat(ctx context.Context) error {
	if _, running := w.nativeChatDecisionTarget(); running {
		return nil
	}
	w.tmuxMu.Lock()
	agent := copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
	w.tmuxMu.Unlock()
	if agent != nil {
		if agent.state == "restarting" {
			return fmt.Errorf("Marshal chat is restarting.")
		}
		if w.hasHealthyMarshalChatWindow(ctx, agent.provider) {
			return nil
		}
	}
	_, err := w.marshalChat(context.WithValue(context.WithValue(ctx, tmuxBackgroundLaunchKey{}, true), retryMarshalChatKey{}, true))
	if err != nil {
		w.reportMarshalStartFailure(err)
	}
	return err
}

func (w *Workspace) openChatFromBoard(ctx context.Context) {
	// A live pane can be focused even while the provider owns its input
	// for a dialog or a turn. Startup and delivery checks are for a new chat.
	if pane := w.sayPane(); pane != "" {
		if dead, err := tmux.IsPaneDead(ctx, pane); err == nil && !dead {
			w.focusChatFromBoard(ctx)
			return
		}
	}
	if _, live := w.nativeChatDecisionTarget(); live && w.nativeChatShown() {
		w.focusNativeChat(true)
		return
	}
	// With no coding CLI at all there is nothing to open: say what every
	// other place says, not the missing binary of the documented first choice.
	if ctx.Err() == nil {
		if pick := app.PickInstalledMarshal(ctx); pick.SetupNeeded() {
			w.setOutput(startup.NoProviderBlockerFor(pick.Blocker, startup.NoProviderAfterBoard), true)
			return
		}
	}
	keys := w.typing.keys
	finish := func(err error) {
		if err != nil {
			w.setOutput(err.Error(), true)
			return
		}
		w.clearChatFailure()
		if w.typing.keys == keys && !w.composing() && w.boardVisible() {
			w.focusChatFromBoard(ctx)
		}
	}
	// A standalone provider that takes over the terminal needs exclusive
	// input. Its launch briefing does not scan the workspace.
	if w.uiEvents == nil || w.directTerminalCommand("/marshal chat") {
		finish(w.ensureMarshalChat(ctx))
		return
	}
	if !w.chatBinding.boardOpen.CompareAndSwap(false, true) {
		return
	}
	if !w.startBackground(ctx, func(workerCtx context.Context) {
		defer w.chatBinding.boardOpen.Store(false)
		err := w.ensureMarshalChat(workerCtx)
		if workerCtx.Err() == nil {
			w.postUI(workerCtx, func() { finish(err) })
		}
	}) {
		w.chatBinding.boardOpen.Store(false)
	}
}

func (w *Workspace) focusChatFromBoard(ctx context.Context) {
	if w.nativeChatShown() {
		w.focusNativeChat(true)
		return
	}
	if err := w.focusMarshalChat(ctx); err != nil {
		// A surviving undocked chat can be opened in its own window.
		if pane := w.sayPane(); pane != "" {
			if selectErr := tmux.SelectWindow(ctx, pane); selectErr == nil {
				return
			}
		}
		w.setOutput(err.Error(), true)
	}
}

// firstUseStateColor is the theme colour of a provider's readiness.
var firstUseStateColor = map[string]string{"verified": "merged", "in use": "merged", "unverified": "waiting", "limited": "failed", "not installed": "dim", "checking": "dim", "verifying": "working"}

// firstUseHeaderLine is the header with no run: the brand and edition, the
// project, NO RUN YET (or PLANNING once a goal exists or architecture is
// accepted, or NEEDS YOU when a decision waits), the inbox, and the clock.
func (v boardVisual) firstUseHeaderLine(w int) (string, []headerSpan) {
	brand := v.bold(v.fg("accent", "MARSHAL"))
	full := brand
	if v.edition != "" && v.edition != "Marshal" {
		full += " " + v.fg("verify", v.edition)
	}
	project := cleanBoard(v.project)
	parts := []headerPart{
		{"brand", full, brand},
	}
	if v.marshalLeads {
		parts = append(parts, headerPart{"mode", v.fg("dim", "Marshal leads"), v.fg("dim", "leads")})
	}
	pick := func(u, a string) string {
		if v.unicode() {
			return u
		}
		return a
	}
	state := func(mark, color, word string) headerPart {
		t := v.fg(color, mark+" ") + v.bold(v.fg(color, word))
		return headerPart{"state", t, t}
	}
	parts = append(parts,
		headerPart{"project", v.fg("dim", "project ") + v.fg("accent", project), v.fg("accent", project)},
		state(pick("○", "-"), "waiting", "NO RUN YET"),
	)
	if v.planning || v.goalGiven {
		// Once a goal exists (requirements, design, architecture) or the
		// architecture is accepted, the Marshal is actively planning rather
		// than sitting idle before a goal.
		parts[len(parts)-1] = state(pick("●", "*"), "working", "PLANNING")
	}
	if v.ownerWaits() {
		// The Marshal waits for the owner before any run exists: the
		// project contract to accept, or files changed to keep or undo.
		parts[len(parts)-1] = state(pick("◆", ">"), "needs", "NEEDS YOU")
	}
	parts = append(parts, v.inboxHeaderPart(v.inboxCount()))
	parts = append(parts, headerPart{"clock", v.fg("dim", v.now.Format("15:04:05")), ""})
	// The edition and the project stay longest: they are what this
	// header is for while no run is open. Provider readiness and host vitals
	// are on the vitals row above. The "Marshal leads" mode part gives way
	// first.
	steps := []string{"mode", "clock", "-inbox", "-project", "-state", "inbox", "-brand", "project", "state", "brand"}
	kept := fitHeaderPartsBy(parts, w-1, v.fg("dim", " · "), steps)
	return v.placeHeader(kept, w)
}

// wrapWords breaks s into lines of at most w cells at spaces.
func wrapWords(s string, w int) []string {
	if w <= 0 {
		return []string{s}
	}
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = word
		case VisibleLen(line)+1+VisibleLen(word) <= w:
			line += " " + word
		default:
			out = append(out, line)
			line = word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// trunc cuts s to w cells with an ellipsis ("." in the ASCII theme).
func (v boardVisual) trunc(s string, w int) string {
	if VisibleLen(s) <= w {
		return s
	}
	ellipsis := "…"
	if !v.unicode() {
		ellipsis = "."
	}
	r := []rune(s)
	for len(r) > 0 && VisibleLen(string(r))+1 > w {
		r = r[:len(r)-1]
	}
	return string(r) + ellipsis
}

// goalElapsed formats how long the Marshal has been working on the active goal
// in compact plain units ("45s", "12m", "1h20m"), matching host_view.go.
func goalElapsed(d time.Duration) string {
	s := int(d.Seconds())
	if s < 0 {
		s = 0
	}
	switch {
	case s >= 3600:
		return fmt.Sprintf("%dh%02dm", s/3600, s%3600/60)
	case s >= 60:
		return fmt.Sprintf("%dm", s/60)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// runFirstUseVerify verifies the armed provider through /harness verify,
// the path the Providers view takes, off the input loop.
func (w *Workspace) runFirstUseVerify() {
	w.firstUse.mu.Lock()
	provider := w.firstUse.armed
	w.firstUse.armed = ""
	if provider == "" || w.firstUse.busy != "" {
		w.firstUse.mu.Unlock()
		return
	}
	w.firstUse.busy = provider
	w.firstUse.mu.Unlock()
	src := w.providerSrc()
	done := func() {
		w.firstUse.mu.Lock()
		w.firstUse.busy = ""
		w.firstUse.mu.Unlock()
	}
	if src == nil {
		done()
		w.memoryAnswer("Cannot verify "+provider+" here: this session has no store.", true)
		return
	}
	model := ""
	for _, p := range w.prov.paint().Snap.Providers {
		if providerWorker(p.Provider) == provider {
			model = p.Model
		}
	}
	// The chip says "verifying" while the probe runs; the result is the
	// chip's new state and one Activity line, never an overlay.
	if !w.startBackground(context.Background(), func(ctx context.Context) {
		text, err := src.VerifyHarness(ctx, provider, model)
		done()
		w.recordVerifyNote(provider, text, err)
		w.refreshProviders(ctx)
		w.requestRepaint()
	}) {
		done()
	}
}

// providerChecked ends Home's offer to check provider once any path (y on
// Home, v in Providers, a typed /harness verify) verified it.
func (w *Workspace) providerChecked(provider string) {
	if provider == "claude-code" {
		provider = "claude"
	}
	w.firstUse.mu.Lock()
	if strings.EqualFold(w.firstUse.needCheck, provider) {
		w.firstUse.needCheck = ""
	}
	w.firstUse.mu.Unlock()
}

// v2MarshalUnchecked is the Marshal's own provider when the v2 readiness
// checklist has not seen it checked yet, "" otherwise. Nothing offers a
// check for it any more: MARSHAL checks a provider when a plan first uses it.
func v2MarshalUnchecked(in v2MarshalIn) string {
	if prov := in.marshalProvider(); prov != "" && in.marshalSide(prov).State == "unchecked" {
		return prov
	}
	return ""
}
