package tui

import (
	"context"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/project"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The Board v2 Marshal collector runs every frame, so it only ever reads
// memory. Everything that costs a file read, a git query, a store read or a
// provider CLI is probed here, off the paint path, at most every
// v2MarshalEvery (and at once when the Marshal chat or its transcript
// changes); a frame paints with the last probe, or with "not known yet"
// before the first one finished.

// v2MarshalEvery is how often the collector's probes run again.
const v2MarshalEvery = 30 * time.Second

// v2CurrentModelEvery bounds how often the Marshal provider's CLI is asked
// which model it would use, when nothing it wrote says so.
const v2CurrentModelEvery = 30 * time.Minute

// v2ProviderOrder is the Workers pane's providers, in the design's order.
var v2ProviderOrder = []string{"claude", "agy", "codex", "opencode"}

// v2MarshalState is the collector's cache: the last probe and what verify
// results said about sign-in.
type v2MarshalState struct {
	// rechecked is when Check again last looked at PATH in this process, and
	// hostRechecked the host's one that an attached window has followed.
	rechecked, hostRechecked time.Time

	mu       sync.Mutex
	reportMu sync.Mutex
	reported map[string]boardSignIn
	probe    v2Probe
	repoAt   time.Time
	repoRoot string
	at       time.Time // when the last probe finished; zero before the first
	key      string    // the chat the last probe read
	running  bool
	// leadRevision prevents a probe from restoring a previous planner choice.
	leadRevision uint64
	// enginesRevision does the same for a look at PATH that the owner asked for.
	enginesRevision uint64
	// choosing is set while Marshal picks the planner after an engine was
	// installed; quietChoice while that is the first try, before the owner is
	// asked. plannersTried is the engines it last tried, and when.
	choosing, quietChoice bool
	plannersTried         []string
	plannersTriedAt       time.Time
	// triedByAsking is set when that try had to ask the owner for the use of a
	// sign-in: the same engines are not tried again by themselves then.
	// plannerFailed says then what stopped it, of the engine plannerAsked.
	triedByAsking bool
	plannerFailed string
	plannerAsked  string
	// onlyTried is the only installed engine, once Marshal has looked whether
	// to take it since it became ready (console_planner.go).
	onlyTried string
	// question is open while the owner chooses the Marshal (planner_choice.go).
	question plannerQuestion
	// signedOut is each provider a verify found not signed in, with the
	// plain reason; a verify that succeeds clears it.
	signedOut map[string]string
	// current is the model each provider's CLI said it would use, and when.
	current   map[string]string
	currentAt map[string]time.Time
	branch    branchState
}

// v2Repo is the project repository as the checklist shows it.
type v2Repo struct {
	OK      bool
	Branch  string
	Head    string
	Changed int
	// NoIdentity lists the Git identity keys that are unset: every build
	// would be refused at dispatch until they are.
	NoIdentity []string
}

// v2Probe is one off-paint reading.
type v2Probe struct {
	SettingsView      settingscatalog.Snapshot
	Lead              string
	Installed         map[string]bool
	Settings          marshal.Settings
	HasSettings       bool
	Repo              v2Repo
	PlatformOK        bool
	Platform          string
	PlatformWhy       string
	Browser           bool
	BrowserWhy        string
	TelemetryOn       bool
	Told              bool
	Session           usage.Session
	HasSession        bool
	CodexModelDefault bool
	// ChosenModel is the model the owner chose for the Marshal on ChosenFor.
	ChosenFor, ChosenModel string
}

// v2ProbeInput is what a probe reads besides the workspace's own state.
type v2ProbeInput struct {
	SettingsView func(context.Context) (settingscatalog.Snapshot, error)
	Root         string
	Chat         v2Chat
	Probing      bool // provider CLIs may be asked (a screen is up, not a test)
	Workdir      string
	Settings     func(context.Context) (marshal.Settings, bool)
}

// v2ProbeParts are the probes; tests replace them so no git, store or
// provider CLI runs.
var v2ProbeParts = struct {
	lead      func(root string) string
	lookPath  func(string) (string, error)
	repo      func(ctx context.Context, root string) v2Repo
	platform  func() (ok bool, host, why string)
	browser   func() (ok bool, why string)
	telemetry func(root string) (on, told bool)
	session   func(provider, path string) (usage.Session, bool)
	current   func(ctx context.Context, provider string) (string, bool)
}{
	lead:      project.SavedPlanner,
	lookPath:  func(name string) (string, error) { return lookPath(name) },
	repo:      defaultV2Repo,
	platform:  app.WorkerPlatform,
	browser:   defaultV2Browser,
	telemetry: app.TelemetryChoice,
	session:   usage.ReadSession,
	current:   defaultV2CurrentModel,
}

// v2Chat is the live Marshal chat, read from memory each frame.
type v2Chat struct {
	Live     bool
	Provider string
	Model    string // the model the session reported, or ""
	Args     []string
	History  string
	// Hosted is a conversation that the Marshal host keeps. What is known about
	// it is in Facts, the same for every surface, and nil until the host has
	// told it. Model, Args and the saved settings then say nothing about it: an
	// attached window has none of them, and the owner can choose another model.
	Hosted bool
	Facts  *control.SessionFacts
}

// runs is the model and the level the conversation uses, "" while unknown.
func (c v2Chat) runs() (model, level string) {
	switch {
	case !c.Hosted:
		return firstNonEmpty(chatModelArg(c.Args), c.Model), chatEffortArg(c.Args)
	case c.Facts == nil:
		return "", ""
	}
	return string(c.Facts.RunsModel), string(c.Facts.RunsLevel)
}

// context is how full the conversation in the host is, in tokens; size is 0
// while the window is unknown.
func (c v2Chat) context() (used, size int, ok bool) {
	if c.Facts == nil || c.Facts.Context == nil || c.Facts.Context.Used == nil || *c.Facts.Context.Used <= 0 {
		return 0, 0, false
	}
	if s := c.Facts.Context.Size; s != nil {
		size = int(max(0, *s))
	}
	return int(*c.Facts.Context.Used), size, true
}

// v2LiveChat is the Marshal chat now open.
func (w *Workspace) v2LiveChat() v2Chat {
	w.chat.mu.Lock()
	if w.chat.tr == nil {
		w.chat.mu.Unlock()
		return v2Chat{}
	}
	chat := v2Chat{Live: true, Provider: canonicalNeutralProvider(w.chat.provider), Model: w.chat.model, Args: slices.Clone(w.chat.args), History: w.chat.historyPath,
		Hosted: hostedConversation(w.chat.tr) != ""}
	w.chat.mu.Unlock()
	if chat.Hosted {
		if log := w.followedThread(); log != nil {
			log.mu.Lock()
			chat.Facts = log.facts // replaced as a whole, never changed
			log.mu.Unlock()
		}
	}
	return chat
}

// chatInProviderPane is always false: Marshal draws the chat itself. The
// last caller's change removes it.
func (w *Workspace) chatInProviderPane() bool { return false }

// v2MarshalSnapshot is the last probe, a copy of what verify said about
// sign-in, and the models the provider CLIs reported. It starts a probe in
// the background when the last one is old or read another chat; it never
// waits for one.
func (w *Workspace) v2MarshalSnapshot(now time.Time, chat v2Chat) (p v2Probe, probed bool, signedOut, current map[string]string) {
	key := chat.Provider + "\x00" + chat.History
	s := &w.v2m
	s.mu.Lock()
	p, probed = s.probe, !s.at.IsZero()
	if s.key != key {
		p.Session, p.HasSession = usage.Session{}, false
	}
	signedOut, current = make(map[string]string, len(s.signedOut)), cloneStrings(s.current)
	for key, reason := range s.signedOut {
		if provider, active := currentAuthProvider(key); active {
			signedOut[provider] = reason
		}
	}
	start := !s.running && (s.at.IsZero() || now.Sub(s.at) >= v2MarshalEvery || s.key != key)
	if start {
		s.running = true
	}
	s.mu.Unlock()
	if start {
		in := w.v2ProbeInput(chat)
		if !w.startBackground(context.Background(), func(ctx context.Context) { w.refreshV2Marshal(ctx, in) }) {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}
	}
	return p, probed, signedOut, current
}

func cloneStrings(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// savePlannerProvider saves a picker choice and updates the Board immediately.
// The caller holds picker.selectionMu to order saves and cache updates.
func (w *Workspace) savePlannerProvider(root, provider string) error {
	if err := w.savePlannerChoice(root, provider); err != nil {
		return err
	}
	w.askPlanner(plannerQuestion{})
	w.noteSavedPlanner(root)
	return nil
}

// plannerRetryEvery is how often the same engines are tried as the planner
// again while none can plan.
const plannerRetryEvery = time.Minute

// The first terminal can save its planner before it chooses a work mode.
// That file change does not wake the host's store watcher or start a chat.
func (w *Workspace) followPlannerChoice() {
	s := &w.v2m
	s.mu.Lock()
	missing := s.probe.Lead == ""
	revision := s.leadRevision
	s.mu.Unlock()
	if !missing {
		return
	}
	lead := project.SavedPlanner(w.providerRoot())
	if lead == "" {
		return
	}
	s.mu.Lock()
	if s.leadRevision != revision || s.probe.Lead != "" {
		s.mu.Unlock()
		return
	}
	s.probe.Lead = lead
	s.leadRevision++
	s.mu.Unlock()
	w.showEngine(lead)
	w.requestRepaint()
}

// noteSavedPlanner shows the saved planner at once, not at the next probe.
func (w *Workspace) noteSavedPlanner(root string) {
	lead := project.SavedPlanner(root)
	s := &w.v2m
	s.mu.Lock()
	s.probe.Lead = lead
	s.leadRevision++
	s.key = "" // Refresh the remaining probe data on the next frame.
	s.mu.Unlock()
	w.showEngine(lead)
}

func installedPlanners(installed func(string) bool) []string {
	var found []string
	for _, name := range v2ProviderOrder {
		if providerspec.CanBeMarshal(name) && installed(name) {
			found = append(found, name)
		}
	}
	return found
}

// tryPlanners is plannerCandidates for the choice of the planner. A try that
// had to ask the owner for the use of a sign-in counts, whatever its answer
// and result: the same question does not come again until the owner looks
// again, an engine is added or one passes its check.
func (w *Workspace) tryPlanners(ctx context.Context) ([]pickerCand, []string) {
	w.permissions.mu.Lock()
	w.permissions.signInAsked = nil
	w.permissions.mu.Unlock()
	cands, waits := w.plannerCandidates(ctx)
	w.permissions.mu.Lock()
	asked := slices.Clone(w.permissions.signInAsked)
	w.permissions.mu.Unlock()
	failed, engine := "", ""
	for _, c := range cands {
		if c.failed != "" && slices.Contains(asked, c.provider) {
			failed, engine = c.failed, c.provider
			break
		}
	}
	found := installedPlanners(func(name string) bool { _, err := v2ProbeParts.lookPath(name); return err == nil })
	s := &w.v2m
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plannerFailed, s.plannerAsked = failed, engine
	if len(asked) > 0 {
		s.plannersTried, s.plannersTriedAt, s.triedByAsking = found, time.Now(), true
	}
	return cands, waits
}

// plannerWait is what stopped the last try that asked the owner, with how to
// try again: "" when nothing did.
func (w *Workspace) plannerWait(again func(engine string) string) string {
	s := &w.v2m
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plannerFailed == "" {
		return ""
	}
	return s.plannerFailed + ". " + again(s.plannerAsked) + " to try again."
}

// beginPlannerChoice reports, with s.mu held, whether the last look at PATH
// found an engine that can plan while none is chosen. The same engines are
// tried again only now and then: signing in often comes after installing.
func (s *v2MarshalState) beginPlannerChoice() bool {
	found := installedPlanners(func(name string) bool { return s.probe.Installed[name] })
	if len(found) == 0 {
		// The same engine installed again is a new chance.
		s.plannersTried = nil
	}
	if s.probe.Lead != "" || s.choosing || s.question.asked || len(found) == 0 {
		return false
	}
	again := slices.Equal(found, s.plannersTried)
	if again && (s.triedByAsking || time.Since(s.plannersTriedAt) < plannerRetryEvery) {
		return false
	}
	s.plannersTried, s.plannersTriedAt, s.triedByAsking, s.plannerFailed = found, time.Now(), false, ""
	s.choosing, s.quietChoice = true, !again
	return true
}

// startPlannerChoice runs the choice beginPlannerChoice asked for.
func (w *Workspace) startPlannerChoice() {
	if !w.startBackground(context.Background(), w.choosePlannerNow) {
		w.v2m.mu.Lock()
		w.v2m.choosing, w.v2m.quietChoice = false, false
		w.v2m.mu.Unlock()
	}
}

// launchSettled reports whether the launch check is over, so the planner
// choice is no longer its own. Its screen may still be open: an engine that
// can plan by now is found without a key.
func (w *Workspace) launchSettled() bool {
	w.launch.mu.Lock()
	defer w.launch.mu.Unlock()
	return w.launch.phase == launchReady
}

// v2ProbeInput gathers, under the workspace's locks, what a probe needs.
func (w *Workspace) v2ProbeInput(chat v2Chat) v2ProbeInput {
	w.mu.RLock()
	rt, st, projectID, wd := w.runtime, w.store, w.projectID, w.workDir
	w.mu.RUnlock()
	in := v2ProbeInput{Root: w.providerRoot(), Chat: chat, Workdir: wd, Probing: w.screenShown() && os.Getenv("MARSHAL_NO_USAGE_PROBES") == ""}
	switch {
	case rt != nil && rt.Marshal() != nil:
		svc := rt.Marshal()
		in.SettingsView = func(ctx context.Context) (settingscatalog.Snapshot, error) {
			return readSettingsView(ctx, svc.Store, svc.ProjectID, in.Root)
		}
		in.Settings = func(ctx context.Context) (marshal.Settings, bool) {
			rec, err := svc.Store.GetMarshalSettings(ctx, svc.ProjectID)
			return rec.Value, err == nil
		}
	case st != nil && projectID != "":
		in.SettingsView = func(ctx context.Context) (settingscatalog.Snapshot, error) {
			return readSettingsView(ctx, st, projectID, in.Root)
		}
		in.Settings = func(ctx context.Context) (marshal.Settings, bool) {
			rec, err := st.GetMarshalSettings(ctx, projectID)
			return rec.Value, err == nil
		}
	}
	return in
}

// refreshV2Marshal runs one probe and stores it. Tests call it directly.
func (w *Workspace) refreshV2Marshal(ctx context.Context, in v2ProbeInput) {
	parts := v2ProbeParts
	if w.executionHost != nil {
		parts.current = w.executionHost.NativeTransport().CurrentModel
	}
	var p v2Probe
	if in.SettingsView != nil {
		var err error
		p.SettingsView, err = in.SettingsView(ctx)
		if err != nil {
			p.SettingsView = settingscatalog.Snapshot{Rows: []settingscatalog.Row{{Key: "settings", Effective: "unavailable", Help: err.Error()}}, Changes: []settingscatalog.Change{}}
		} else {
			// The Marshal's own model and effort are shown for the
			// provider that is the Marshal now (marshal_own_model.go).
			own := describeOwnRowsForWeb(w, ctx, &p.SettingsView)
			p.ChosenFor, p.ChosenModel = own.provider, firstNonEmpty(own.model, own.prefModel)
			p.CodexModelDefault = own.provider == "codex" && !own.unread && own.model == "" && own.prefModel == ""
		}
	}
	s := &w.v2m
	s.mu.Lock()
	leadRevision, enginesRevision := s.leadRevision, s.enginesRevision
	s.mu.Unlock()
	p.Lead = parts.lead(in.Root)
	p.Installed = map[string]bool{}
	for _, name := range v2ProviderOrder {
		_, err := parts.lookPath(name)
		p.Installed[name] = err == nil
	}
	refreshHostSetup(p.Installed)
	if in.Settings != nil {
		p.Settings, p.HasSettings = in.Settings(ctx)
	}
	if !p.HasSettings {
		p.Settings = marshal.DefaultSettings()
	}
	// Transcript and settings refreshes need no git subprocesses.
	root := firstNonEmpty(in.Root, in.Workdir)
	s.mu.Lock()
	p.Repo = s.probe.Repo
	checkRepo := root != s.repoRoot || time.Since(s.repoAt) >= 5*time.Minute
	s.mu.Unlock()
	if checkRepo {
		repoCtx, cancel := context.WithTimeout(ctx, launchScanPartTimeout)
		p.Repo = parts.repo(repoCtx, root)
		cancel()
	}
	p.PlatformOK, p.Platform, p.PlatformWhy = parts.platform()
	p.Browser, p.BrowserWhy = parts.browser()
	p.TelemetryOn, p.Told = parts.telemetry(in.Root)
	if in.Chat.Live && in.Chat.History != "" {
		p.Session, p.HasSession = parts.session(in.Chat.Provider, in.Chat.History)
	}
	// Before the chat runs, the model its CLI would use is asked through the
	// provider registry, at most every v2CurrentModelEvery and never from a
	// test. Claude Code answers only by starting a session (a model call),
	// and a model call is never made without the owner's key, so Claude's
	// model is read from its transcript once the chat runs, or from its last
	// verified harness profile.
	marshalProvider := firstNonEmpty(in.Chat.Provider, p.Lead)
	ask := in.Probing && !in.Chat.Live && marshalProvider != "" && marshalProvider != "claude" && p.Installed[marshalProvider]
	if ask {
		w.v2m.mu.Lock()
		ask = time.Since(w.v2m.currentAt[marshalProvider]) >= v2CurrentModelEvery
		if ask {
			if w.v2m.currentAt == nil {
				w.v2m.currentAt = map[string]time.Time{}
			}
			w.v2m.currentAt[marshalProvider] = time.Now()
		}
		w.v2m.mu.Unlock()
	}
	var current string
	if ask {
		if m, ok := parts.current(ctx, marshalProvider); ok {
			current = m
		}
	}
	// The provider overview (verified models, lanes, cooldowns) is read
	// again when it is old, by the same read the Providers view makes.
	w.prov.mu.Lock()
	stale := time.Since(w.prov.snap.At) >= 30*time.Second
	w.prov.mu.Unlock()
	if stale && w.providerSrc() != nil {
		w.refreshProviders(ctx)
	}
	settled := w.launchSettled()
	s.mu.Lock()
	if s.leadRevision == leadRevision {
		s.key = in.Chat.Provider + "\x00" + in.Chat.History
	} else {
		p.Lead = s.probe.Lead
	}
	if s.enginesRevision != enginesRevision {
		p.Installed = s.probe.Installed
	}
	if checkRepo {
		s.repoRoot, s.repoAt = root, time.Now()
	}
	changed := s.at.IsZero() || !reflect.DeepEqual(s.probe, p) || current != "" && current != s.current[marshalProvider]
	s.probe, s.at, s.running = p, time.Now(), false
	choose := settled && s.beginPlannerChoice()
	if current != "" {
		if s.current == nil {
			s.current = map[string]string{}
		}
		s.current[marshalProvider] = current
	}
	s.mu.Unlock()
	if choose {
		w.startPlannerChoice()
	}
	if changed {
		w.requestRepaint()
	}
}

type boardSignIn struct {
	check  app.ProviderCheck
	status app.ProviderAuthStatus
}

// The Board can know more than a metadata probe. Publish changes off
// the paint path, using the same decision the operator sees.
func (w *Workspace) cacheBoardSignIn(rt *app.Runtime, name string, check app.ProviderCheck, status app.ProviderAuthStatus) {
	if !rt.ProviderChecksRun() {
		return
	}
	s := &w.v2m
	s.mu.Lock()
	defer s.mu.Unlock()
	next := boardSignIn{check, status}
	if s.reported[name] == next {
		return
	}
	if s.reported == nil {
		s.reported = make(map[string]boardSignIn)
	}
	previous := s.reported[name]
	s.reported[name] = next
	if status == "" || (status == check.Auth.Status && previous.check != check) {
		return
	}
	w.startBackground(context.Background(), func(context.Context) {
		s.reportMu.Lock()
		defer s.reportMu.Unlock()
		s.mu.Lock()
		current := s.reported[name] == next
		s.mu.Unlock()
		if current {
			rt.CacheBoardSignIn(name, check, status)
		}
	})
}

// noteV2Verify records what a verify of provider said about its sign-in: a
// failure classified as a missing sign-in marks it not signed in, and a
// success clears that.
func (w *Workspace) noteV2Verify(provider string, err error) {
	if w == nil {
		return
	}
	name := firstNonEmpty(canonicalNeutralProvider(provider), providerWorker(provider))
	if name == "" {
		return
	}
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	signedOut := verifySignedOut(name, err)
	if err == nil {
		rt.NoteProviderSignedIn(name, "Successful harness check")
	} else if signedOut {
		rt.NoteProviderAuthFailure(name)
	}
	s := &w.v2m
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err == nil:
		delete(s.signedOut, authProviderKey(name))
	case signedOut:
		if s.signedOut == nil {
			s.signedOut = map[string]string{}
		}
		s.signedOut[authProviderKey(name)] = notSignedInReason(name)
	}
}

// v2AuthUnavailable is each provider this workspace found not signed in
// while opening a chat or running a worker, with its message.
func (w *Workspace) v2AuthUnavailable() map[string]string {
	w.mu.RLock()
	sessionID, workDir := w.sessionID, w.workDir
	w.mu.RUnlock()
	keys := authWorkspaceKeys(sessionID, workDir, w.providerRoot())
	out := map[string]string{}
	authUnavailableMu.RLock()
	for _, k := range keys {
		for key, msg := range authUnavailableState[k] {
			if p, current := currentAuthProvider(key); current {
				out[p] = msg
			}
		}
	}
	authUnavailableMu.RUnlock()
	return out
}

// defaultV2Repo is the repository's branch, short commit and how many paths
// differ from it, by the launch scan's read-only git runner.
func defaultV2Repo(ctx context.Context, root string) v2Repo {
	if root == "" {
		return v2Repo{}
	}
	branch, err := scanGitOutput(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return v2Repo{}
	}
	r := v2Repo{OK: true, Branch: strings.TrimSpace(string(branch))}
	if head, err := scanGitOutput(ctx, root, "rev-parse", "--short", "HEAD"); err == nil {
		r.Head = strings.TrimSpace(string(head))
	}
	if status, err := scanGitOutput(ctx, root, "status", "--porcelain"); err == nil {
		for _, l := range strings.Split(string(status), "\n") {
			if strings.TrimSpace(l) != "" {
				r.Changed++
			}
		}
	}
	r.NoIdentity = doctor.MissingGitIdentity(func(key string) (string, error) {
		out, err := scanGitOutput(ctx, root, "config", "--get", key)
		return string(out), err
	})
	return r
}

// defaultV2Browser is whether a link can open in a browser here, the way
// openArchitectureBrowser opens one, and why not when it cannot.
func defaultV2Browser() (bool, string) {
	switch runtime.GOOS {
	case "darwin":
		if os.Getenv("SSH_CONNECTION") != "" && os.Getenv("DISPLAY") == "" {
			return false, "no display"
		}
		if _, err := exec.LookPath("open"); err != nil {
			return false, "no open command"
		}
		return true, ""
	case "windows":
		return true, ""
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false, "no display"
	}
	if _, err := exec.LookPath("xdg-open"); err != nil {
		return false, "no xdg-open"
	}
	return true, ""
}

// defaultV2CurrentModel asks the provider registry which model the
// installed CLI would use now; a provider whose CLI does not report one
// answers false.
func defaultV2CurrentModel(ctx context.Context, provider string) (string, bool) {
	return app.NativeCurrentModel(ctx, provider)
}
