package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The Team and Architecture pages' actions. Each one is offered only while
// the state it was offered for still holds (its attempt id is a digest of
// that state, checked again when the admitted action starts), names an
// existing terminal writer, and carries no path, command or credential from
// the browser:
//
//	team/provider.verify         the harness verify the Providers view runs
//	team/provider.route-around   the same reassign route, task by task
//	team/provider.signin.start   the command that signs the provider in; the
//	                             owner types it in a terminal of their own
//	team/session.import.request  an earlier-session candidate by opaque id,
//	                             read only under the operator's read grant
//	team/chat.retry              opens the Marshal's conversation that did not
//	                             start, as Enter in the terminal does
//	team/chat.new                begins a new one, as /view chat new
//	team/architecture.open       the accepted architecture on its read-only
//	                             review, never the review that can Accept
//	team/architecture.sync       the next revision Marshal writes from the
//	                             code with no model, registered as the
//	                             pending architecture; it accepts nothing
//	team/telemetry.choose        the usage counts choice the terminal asks
//	team/crash-reports.choose    the automatic crash report preference
//	                             (always, never or ask), as /marshal settings
//	                             crash-reports sets it
//	team/tools.reconnect         a new connection to Marshal's own tools for
//	                             the chat that lost them or never had them
//	team/update.install          the release that the update check found, as
//	                             /update install puts it in place

// webImportCandidate is one earlier-session source for this project.
type webImportCandidate struct {
	Provider string
	Folder   string
	Granted  bool
	// Sessions and Last are 0 and nil while they are not known.
	Sessions int
	Last     *time.Time
}

// webTeamParts are the effects and reads behind the team actions; tests
// replace them.
var webTeamParts struct {
	providers  func(ctx context.Context, w *Workspace) []store.ProviderStatus
	candidates func(ctx context.Context, w *Workspace) []webImportCandidate
	load       func(ctx context.Context, w *Workspace, provider, folder string) error
	request    func(w *Workspace, provider, folder string)
	accepted   func(ctx context.Context, w *Workspace) (int64, string)
	openReview func(ctx context.Context, w *Workspace, digest string) error
	generate   func(ctx context.Context, w *Workspace, allowNew bool) (app.GeneratedRevision, error)
}

// The defaults are set in init: a literal would be an initialization cycle
// through the permission queue.
func init() {
	webTeamParts.providers = func(ctx context.Context, w *Workspace) []store.ProviderStatus {
		src := w.providerSrc()
		if src == nil {
			return nil
		}
		rows, err := src.ProviderOverview(ctx)
		if err != nil {
			return nil
		}
		// As the Providers view reads them: installed providers never
		// verified are rows too, so a fresh install can be checked.
		return append(slices.Clone(rows), installedRows(rows, w.installedProviders())...)
	}
	webTeamParts.candidates = func(ctx context.Context, w *Workspace) []webImportCandidate {
		// Importing earlier sessions is an advanced typed command (/sessions,
		// /continue), not a Web action: the Board never looks at the provider
		// folders to offer one, so no earlier-session source is listed.
		return nil
	}
	webTeamParts.load = func(ctx context.Context, w *Workspace, provider, folder string) error {
		_, err := w.continueEarlierWork(ctx, provider, folder)
		return err
	}
	webTeamParts.request = func(w *Workspace, provider, folder string) {
		w.permissions.mu.Lock()
		if w.permissions.continuations == nil {
			w.permissions.continuations = make(map[string]string)
		}
		w.permissions.continuations[filepath.Clean(folder)] = provider
		w.permissions.mu.Unlock()
		w.queuePermission(permission.Request{Kind: "read", Object: folder, Scope: "this project, until revoked, read-only", Who: "Marshal", Reason: "Load earlier " + provider + " work for this project", ContinuationProvider: provider})
	}
	webTeamParts.accepted = func(ctx context.Context, w *Workspace) (int64, string) {
		if w.runtime == nil {
			return 0, ""
		}
		return w.runtime.AcceptedArchitecture(ctx)
	}
	webTeamParts.generate = func(ctx context.Context, w *Workspace, allowNew bool) (app.GeneratedRevision, error) {
		return w.registerGeneratedRevision(ctx, allowNew)
	}
	webTeamParts.openReview = func(ctx context.Context, w *Workspace, digest string) error {
		if w.runtime == nil {
			return errNoRuntime
		}
		// An accepted Manual review may still be serving the proposal page.
		// Release its lease before opening the saved, read-only view.
		if w.manualModeSeen.Load() {
			m := w.marshalSession()
			m.mu.Lock()
			previous := m.architecture
			if previous != nil && (previous.ReadOnly || m.manualArchitecture == nil && previous.SourceContractDigest == "") {
				m.architecture, m.manualArchitecture = nil, nil
				m.manualArchitectureGoal = model.GoalContract{}
			} else {
				previous = nil
			}
			m.mu.Unlock()
			if err := previous.Close(); err != nil {
				return err
			}
		}
		// One review at a time holds the lease: the page's own earlier
		// map is closed first; a pending review the owner has open keeps it
		// and the open is refused.
		w.webTeam.mu.Lock()
		old := w.webTeam.review
		w.webTeam.review = nil
		w.webTeam.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		session, err := w.runtime.StartAcceptedArchitectureReview(ctx, "", w.sessionID, digest, app.ArchitectureReviewHooks{
			KnownSecrets:   func() []string { return w.GetUIState().KnownSecrets },
			FrameAncestors: w.webBoardOrigins,
		})
		if err != nil {
			return err
		}
		w.webTeam.mu.Lock()
		w.webTeam.review = session
		w.webTeam.mu.Unlock()
		return nil
	}
}

// webTeamState is what the team actions keep between calls.
type webTeamState struct {
	mu     sync.Mutex
	review *app.ArchitectureReviewSession
}

// closeWebTeamReview ends the accepted architecture's read-only review the
// Architecture page opened.
func (w *Workspace) closeWebTeamReview() {
	w.webTeam.mu.Lock()
	old := w.webTeam.review
	w.webTeam.review = nil
	w.webTeam.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

func teamDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:8])
}

// webCandidateID is a candidate's opaque id: the browser names it, the
// Board resolves it to a provider and folder itself.
func webCandidateID(project string, c webImportCandidate) string {
	return teamDigest("import", project, c.Provider, c.Folder)
}

func webProviderBinding(p store.ProviderStatus, now time.Time) string {
	return teamDigest("provider", providerWorker(p.Provider), p.Model, providerState(p, now), fmt.Sprint(p.VerifiedAt.Unix()), fmt.Sprint(p.LimitUntil.Unix()))
}

// providerRoutePlan is where the open run's routable tasks on from would go
// (the first other provider that is ready) and which tasks move.
func providerRoutePlan(rows []store.ProviderStatus, from string, tasks []marshal.Task, now time.Time) (string, []string) {
	to := ""
	for _, p := range rows {
		if to == "" && providerWorker(p.Provider) != providerWorker(from) && providerState(p, now) == "ready" {
			to = providerWorker(p.Provider)
		}
	}
	var ids []string
	for _, t := range tasks {
		if providerWorker(t.Worker) == providerWorker(from) && routableTask(t) {
			ids = append(ids, t.PlanTaskID)
		}
	}
	return to, ids
}

func (w *Workspace) webRunTasks() []marshal.Task {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if p := w.state.Marshal; p != nil {
		return slices.Clone(p.run.Tasks)
	}
	return nil
}

// webTeamCapabilities lists the team actions the Board takes now.
func (w *Workspace) webTeamCapabilities(ctx context.Context) []webboard.SettingCapability {
	var caps []webboard.SettingCapability
	add := func(op, id, binding string, rev int64, values ...string) {
		caps = append(caps, webboard.SettingCapability{Op: op, Target: webboard.Target{Kind: "team", ID: id}, Revision: rev, AttemptID: binding, Values: values})
	}
	now := time.Now()
	w.v2m.mu.Lock()
	offerPlanner := w.v2m.probe.Installed != nil && (w.v2m.probe.Lead == "" || w.marshalStartWhy.Load() != nil)
	w.v2m.mu.Unlock()
	if offerPlanner {
		if card, ok := w.plannerCard(now); ok && w.plannerAsked().over == "" {
			for _, choice := range card.Choices {
				provider, check := strings.CutPrefix(choice.Value, "check:")
				op := "team/provider.choose"
				if check {
					op = "team/provider.check"
				}
				add(op, provider, teamDigest(card.Revision, choice.Value), 0, choice.Label)
			}
		}
	}
	rows := webTeamParts.providers(ctx, w)
	tasks := w.webRunTasks()
	w.v2m.mu.Lock()
	probed, told, telemetry := !w.v2m.at.IsZero(), w.v2m.probe.Told, w.v2m.probe.TelemetryOn
	w.v2m.mu.Unlock()
	signIn := w.v2ReadyState()
	signIn.mu.Lock()
	signedOut, signing := slices.Clone(signIn.signedOut), signIn.signingIn
	signIn.mu.Unlock()
	for _, p := range rows {
		name := providerWorker(p.Provider)
		binding := webProviderBinding(p, now)
		if !providerInLimit(p, now) {
			add("team/provider.verify", name, binding, 0)
		}
		if to, ids := providerRoutePlan(rows, name, tasks, now); to != "" && len(ids) > 0 {
			add("team/provider.route-around", name, teamDigest(binding, to, strings.Join(ids, ",")), 0)
		}
		if slices.Contains(signedOut, name) && signing != name {
			add("team/provider.signin.start", name, teamDigest(binding, "signin"), 0)
		}
	}
	if probed && telemetry && !told {
		add("team/telemetry.choose", "telemetry", teamDigest("telemetry"), 0, "keep", "off")
	}
	if crashsend.AutoReports {
		// Bound to the saved value: a choice made elsewhere meanwhile
		// refuses the stale one.
		current := settingscatalog.UserPreference(settingscatalog.CrashReportsKey)
		add("team/crash-reports.choose", settingscatalog.CrashReportsKey, teamDigest("crash-reports", current), 0, settingscatalog.CrashReportsValues...)
	}
	project := w.webProjectID()
	for _, c := range webTeamParts.candidates(ctx, w) {
		add("team/session.import.request", webCandidateID(project, c), teamDigest("import", c.Provider, c.Folder, fmt.Sprint(c.Granted)), 0)
		caps[len(caps)-1].About = &webboard.SessionsAbout{Provider: c.Provider, Sessions: c.Sessions, Last: c.Last}
	}
	if binding := w.webReconnectBinding(); binding != "" {
		add("team/tools.reconnect", "marshal-tools", binding, 0)
	}
	caps = append(caps, w.webChatCapabilities(ctx)...)
	if tag := w.webUpdateOffered(); tag != "" {
		add("team/update.install", "marshal", teamDigest("update", w.buildVersion(), tag), 0, tag)
	}
	if rev, digest := webTeamParts.accepted(ctx, w); digest != "" {
		add("team/architecture.open", "architecture", digest, rev)
		// The next revision is written against the accepted one, whatever
		// the code says by then: the owner reads it before any Accept.
		source := []string{"sync", digest}
		if w.runtime != nil {
			if commit := w.runtime.ArchitectureRevisionCommit(ctx); commit != "" {
				source = append(source, commit)
			}
		}
		add("team/architecture.sync", "architecture", teamDigest(source...), rev, "review", "allow")
	}
	return caps
}

func (w *Workspace) webProjectID() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.settingsProjectLocked()
}

// webTeamCommand admits a team action against the capabilities offered now,
// journals its start and returns the effect to run after the commit.
func (w *Workspace) webTeamCommand(a webboard.Action) webboard.Result {
	if a.Command == nil || a.Commit == nil {
		return refused("Team authority is unavailable.")
	}
	i := *a.Command
	var payload webboard.SettingPayload
	if json.Unmarshal([]byte(i.Value), &payload) != nil {
		return refused("Invalid team payload.")
	}
	var execute func() webboard.Result
	result := a.Commit(func() webboard.Result {
		if w.store == nil {
			return refused("Team authority is unavailable.")
		}
		w.mu.RLock()
		current := w.settingsProjectLocked() == i.ProjectID && webboard.SettingsEpoch(w.webSettingsFenceLocked()) == i.ProjectEpoch
		w.mu.RUnlock()
		if !current {
			return refused("The project or session changed.")
		}
		var offered bool
		for _, c := range w.webTeamCapabilities(context.Background()) {
			if c.Op == i.Op && c.Target.ID == i.Key && c.AttemptID == i.AttemptID && c.Revision == i.Revision {
				offered = true
			}
		}
		if !offered {
			return refused("That action is not available now; refresh and look again.")
		}
		if err := w.store.StartWebRequest(context.Background(), i, i.AttemptID); err != nil {
			return refused("The team action journal could not be recorded.")
		}
		execute = func() webboard.Result {
			ctx := w.workers.context()
			res, effect := w.webTeamEffect(ctx, i, payload)
			status, code := "applied", "applied"
			if res.Status == "refused" {
				status, code = "refused", "refused"
			}
			effects := []string{}
			if res.Status != "refused" {
				effects = []string{effect}
			}
			_ = w.store.FinishWebRequest(context.Background(), i, store.WebReceipt{RequestID: i.RequestID, Status: status, Code: code, Revision: i.Revision, Effects: effects, Result: res.Text})
			w.requestRepaint()
			return res
		}
		return webboard.Result{Status: "started"}
	})
	if execute != nil {
		return execute()
	}
	return result
}

// webTeamEffect runs an admitted action. Its answer never carries a link.
func (w *Workspace) webTeamEffect(ctx context.Context, i store.WebIntent, p webboard.SettingPayload) (webboard.Result, string) {
	now := time.Now()
	switch i.Op {
	case "team/provider.choose", "team/provider.check":
		var msg string
		var err error
		if i.Op == "team/provider.check" {
			msg, err = w.checkPlanner(context.WithValue(ctx, commandSourceKey{}, commandSourceWeb), i.Key)
		} else {
			msg, err = w.selectFirstPlanner(i.Key)
		}
		if err != nil {
			return refusedErr(err), ""
		}
		return webboard.Result{Status: "done", Text: msg}, i.Op
	case "team/provider.verify", "team/provider.route-around":
		src := w.providerSrc()
		if src == nil {
			return refused("Providers are unavailable."), ""
		}
		var row store.ProviderStatus
		rows := webTeamParts.providers(ctx, w)
		for _, r := range rows {
			if providerWorker(r.Provider) == i.Key {
				row = r
			}
		}
		if i.Op == "team/provider.verify" {
			w.prov.mu.Lock()
			busy := w.prov.busy != "" || w.prov.routing != ""
			if !busy {
				w.prov.busy = row.Provider
			}
			w.prov.mu.Unlock()
			if busy {
				return refused("Another provider action is running; try again when it finishes."), ""
			}
			text, err := src.VerifyHarness(ctx, row.Provider, row.Model)
			w.prov.mu.Lock()
			w.prov.busy = ""
			w.prov.mu.Unlock()
			msg, isErr := w.recordVerifyNote(row.Provider, text, err)
			w.wakeProviders()
			if isErr {
				return refused(noteSummary(msg)), ""
			}
			return webboard.Result{Status: "done", Text: noteSummary(msg)}, "provider-verify"
		}
		to, ids := providerRoutePlan(rows, i.Key, w.webRunTasks(), now)
		if to == "" || len(ids) == 0 {
			return refused("No task waits to move, or no other provider is ready."), ""
		}
		w.prov.mu.Lock()
		busy := w.prov.busy != "" || w.prov.routing != ""
		if !busy {
			w.prov.routing = row.Provider
		}
		w.prov.mu.Unlock()
		if busy {
			return refused("Another provider action is running; try again when it finishes."), ""
		}
		var moved, failed []string
		for _, id := range ids {
			if _, err := src.RouteTask(ctx, id, to); err != nil {
				failed = append(failed, id+": "+err.Error())
			} else {
				moved = append(moved, id)
			}
		}
		w.prov.mu.Lock()
		w.prov.routing = ""
		w.prov.mu.Unlock()
		w.wakeProviders()
		if len(failed) > 0 {
			return refused("Route around " + i.Key + " failed for " + RedactContent(strings.Join(failed, "; "), nil)), ""
		}
		return webboard.Result{Status: "done", Text: fmt.Sprintf("Routed %s from %s to %s; choose Ctrl+K Continue or use the Web Continue button.", strings.Join(moved, ", "), i.Key, to)}, "provider-route"
	case "team/provider.signin.start":
		// A click never takes the owner's terminal, and no sign-in runs
		// through the Web.
		return webboard.Result{Status: "done", Text: "To sign in to " + i.Key + ", type  marshal " + i.Key + " login  in a terminal in this project's folder. Marshal checks " + i.Key + " again when it ends."}, "provider-signin-command"
	case "team/telemetry.choose":
		keep := p.Value == "keep"
		w.markTelemetryChoice(keep)
		if err := w.saveTelemetryChoice(ctx, keep); err != nil {
			return refused("Could not save the usage counts choice: " + RedactContent(err.Error(), nil)), ""
		}
		return webboard.Result{Status: "done", Text: "Usage counts choice saved: " + p.Value + "."}, "telemetry-choice"
	case "team/crash-reports.choose":
		answer, err := w.applyUserSetting(settingscatalog.CrashReportsKey, p.Value, "owner")
		if err != nil {
			return refused("Could not save the crash report choice: " + RedactContent(err.Error(), nil)), ""
		}
		return webboard.Result{Status: "done", Text: answer}, "crash-reports-choice"
	case "team/session.import.request":
		project := w.webProjectID()
		for _, c := range webTeamParts.candidates(ctx, w) {
			if webCandidateID(project, c) != i.Key {
				continue
			}
			// As the launch scan decides, per edition: a stored grant is
			// read directly where reads are not queued and goes through the
			// owner's permission queue where they are; with no grant the
			// queueing edition leaves the owner's denial alone and the
			// other asks for the read.
			switch {
			case c.Granted && !launchEarlierWorkThroughQueue:
				if err := webTeamParts.load(ctx, w, c.Provider, c.Folder); err != nil {
					return refused("Earlier " + c.Provider + " work could not be loaded: " + RedactContent(err.Error(), nil)), ""
				}
				return webboard.Result{Status: "done", Text: "Loaded earlier " + c.Provider + " sessions under the read grant."}, "earlier-session-read"
			case c.Granted || !launchEarlierWorkThroughQueue:
				webTeamParts.request(w, c.Provider, c.Folder)
				return webboard.Result{Status: "done", Text: "Asked the permission queue about earlier " + c.Provider + " sessions. Answer it in the terminal; nothing was read yet."}, "read-grant-request"
			}
			return refused("Earlier " + c.Provider + " sessions have no read grant and none is asked for here; nothing was read."), ""
		}
		return refused("That earlier-session source is no longer offered."), ""
	case "team/tools.reconnect":
		text, err := w.webReconnectTools(ctx, i.AttemptID)
		if err != nil {
			return refused(webSentence(err)), ""
		}
		return webboard.Result{Status: "done", Text: text}, "tools-reconnected"
	case "team/update.install":
		text, err := w.webInstallUpdate(ctx, i.AttemptID)
		if err != nil {
			return refused(webSentence(err)), ""
		}
		return webboard.Result{Status: "done", Text: text}, "update-installed"
	case webChatRetry, webChatNew:
		text, err := w.webOpenChat(ctx, i.Op)
		if err != nil {
			return refused(webSentence(err)), ""
		}
		return webboard.Result{Status: "done", Text: text}, "conversation-opened"
	case "team/architecture.open":
		if err := webTeamParts.openReview(ctx, w, i.AttemptID); err != nil {
			return refused("The accepted architecture could not be opened: " + RedactContent(err.Error(), nil)), ""
		}
		return webboard.Result{Status: "done", Text: "The accepted architecture is shown below, read only."}, "architecture-review-opened"
	case "team/architecture.sync":
		revision, err := webTeamParts.generate(ctx, w, p.Value == "allow")
		if err != nil {
			return refused("The next revision could not be written from the code: " + RedactContent(err.Error(), nil)), ""
		}
		text, effect := generatedRevisionAnswer(revision)
		return webboard.Result{Status: "done", Text: RedactContent(text, nil)}, effect
	}
	return refused("This team operation is unavailable."), ""
}
