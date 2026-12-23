package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

type settingsActorKey struct{}

// settingsActor names who a settings change is recorded for. A command given
// on this machine without an actor is the owner's. An explicit actor, even an
// empty one, never becomes the owner by default.
func settingsActor(ctx context.Context) (actor string, explicit bool) {
	if actor, explicit = ctx.Value(settingsActorKey{}).(string); explicit {
		return actor, true
	}
	return "owner", false
}

func formatSettingsView(rows []settingscatalog.Row, changes []store.SettingChange) string {
	var out strings.Builder
	writeRow := func(r settingscatalog.Row) {
		shown := r.Effective
		if shown == "" && r.LockedReason != "" {
			shown = "none"
		}
		fmt.Fprintf(&out, "%s %s", r.Key, shown)
		if r.Units != "" && r.Effective != "" {
			fmt.Fprintf(&out, " %s", r.Units)
		}
		fmt.Fprintf(&out, " · %s · %s", r.Scope, r.Source)
		if r.Value != r.Effective {
			fmt.Fprintf(&out, " · configured %q", r.Value)
		}
		if r.LockedReason != "" {
			// A locked row shows its value and the reason, never an edit hint.
			fmt.Fprintf(&out, " · locked: %s", r.LockedReason)
		} else if r.OwnerOnly {
			out.WriteString(" · owner only")
		}
		fmt.Fprintf(&out, " · %s\n", r.Applies)
	}
	// Everyday rows first, then Advanced (quiet, the defaults suit most
	// projects), then what the build fixes.
	var everyday, advanced, build []settingscatalog.Row
	for _, r := range foldChoiceRows(rows) {
		switch {
		case r.Scope == "build":
			build = append(build, r)
		case r.Advanced:
			advanced = append(advanced, r)
		default:
			everyday = append(everyday, r)
		}
	}
	for _, r := range everyday {
		writeRow(r)
	}
	if len(advanced) > 0 {
		out.WriteString("Advanced (the defaults suit most projects):\n")
		for _, r := range advanced {
			writeRow(r)
		}
	}
	if len(build) > 0 {
		out.WriteString("About this build:\n")
		for _, r := range build {
			writeRow(r)
		}
	}
	if len(changes) > 0 {
		out.WriteString("Recent changes:\n")
	}
	for _, c := range changes {
		fmt.Fprintf(&out, "r%d %s: %s → %s · %s · %s\n", c.Revision, c.Key, c.Old, c.New, c.Actor, c.At.Format("2006-01-02 15:04:05Z07:00"))
	}
	return strings.TrimSpace(out.String())
}

// The names of the joined rows.
const (
	marshalChoiceRow = "marshal model and effort"
	workerChoiceRow  = " workers: model and effort"
)

// foldChoiceRows shows a model and its effort as ONE row, the way the Web
// Board does: <provider>-worker-model with <provider>-worker-effort, and the
// Marshal's own model with its effort. The row says how to set both. The keys
// themselves still work in /marshal settings. The configured, effective and
// next values are each joined from their own halves, so a locked or Marshal
// row keeps the value it really shows.
func foldChoiceRows(rows []settingscatalog.Row) []settingscatalog.Row {
	byKey := make(map[string]settingscatalog.Row, len(rows))
	for _, r := range rows {
		byKey[r.Key] = r
	}
	half := func(v string) string {
		if v == "" {
			return "provider default"
		}
		return v
	}
	pair := func(m, e string) string { return "model " + half(m) + " · effort " + half(e) }
	out := make([]settingscatalog.Row, 0, len(rows))
	for _, r := range rows {
		if model, ok := strings.CutSuffix(r.Key, "-effort"); ok {
			if _, paired := byKey[model+"-model"]; paired && (r.Key == settingscatalog.MarshalEffortKey || settingscatalog.IsWorkerDefaultKey(r.Key)) {
				continue // shown with its model
			}
		}
		prefix, ok := strings.CutSuffix(r.Key, "-model")
		effort, paired := byKey[prefix+"-effort"]
		if !ok || !paired || !(r.Key == settingscatalog.MarshalModelKey || settingscatalog.IsWorkerDefaultKey(r.Key)) {
			out = append(out, r)
			continue
		}
		joined := r
		joined.Units = ""
		joined.Value = pair(r.Value, effort.Value)
		joined.Effective = pair(r.Effective, effort.Effective)
		joined.Next = pair(firstNonEmpty(r.Next, r.Effective), firstNonEmpty(effort.Next, effort.Effective))
		if r.Key == settingscatalog.MarshalModelKey {
			joined.Key = marshalChoiceRow
			joined.Applies = "next chat start · m picker"
		} else {
			joined.Key = strings.TrimSuffix(prefix, "-worker") + workerChoiceRow
			joined.Applies = "next choice · /model " + strings.TrimSuffix(prefix, "-worker") + " <model> <effort>"
		}
		if joined.LockedReason == "" {
			joined.LockedReason = effort.LockedReason
		}
		out = append(out, joined)
	}
	return out
}

func settingChangeNotice(c store.SettingChange) string {
	c = c.ForAudit()
	applies := c.Applies
	if applies == "" {
		applies = "next run"
	}
	timing := ". Applies to " + applies
	if applies == "between goals" {
		timing = " · applies between goals"
	}
	return fmt.Sprintf("Settings r%d: %s changed %s → %s by %s%s. [%s]", c.Revision, c.Key, c.Old, c.New, c.Actor, timing, c.ID)
}

func (w *Workspace) submitSettingProposal(ctx context.Context, p marshalProposal, begin func() error) error {
	if w.runtime == nil {
		return errNoRuntime
	}
	req := permission.Request{ProposalID: p.occurrence, Kind: "marshal-command", Object: p.command(), Scope: "This project, from the next run.", Who: p.requester(), Reason: "Change this setting as proposed."}
	if pending, err := w.runtime.PendingSettingRaise(ctx, req); err != nil {
		return err
	} else if pending.IsSettingRaise() {
		w.queuePermission(pending)
		return nil
	}
	// An unverified file may be reviewed, but cannot change a setting itself.
	inspect := req.Who != "Marshal"
	review, changes, err := w.runtime.ApplyProposedSetting(ctx, req, false, inspect, begin)
	if err == nil && (review.IsSettingRaise() || inspect) {
		if review.IsSettingRaise() {
			req = review
		}
		w.queuePermission(req)
		return nil
	}
	for _, change := range changes {
		w.noteProposedSetting(change)
	}
	outcome := "applied"
	if err != nil {
		outcome = "rejected"
		w.saveProposalRefusalReceipt(ctx, req.ProposalID, err)
	}
	if saveErr := w.store.ResolveMarshalProposal(context.WithoutCancel(ctx), w.projectID, req.ProposalID, outcome); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	// Live MCP reconciles the durable result even when application was refused.
	if begin != nil {
		return nil
	}
	return err
}

func (w *Workspace) noteProposedSetting(c store.SettingChange) {
	if w.firstSettingNotice(c.ID) {
		w.RecordActivity(hideSettingChangeID(settingChangeNotice(c)))
	}
}

func (w *Workspace) firstSettingNotice(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.firstSettingNoticeLocked(id)
}

func (w *Workspace) firstSettingNoticeLocked(id string) bool {
	if w.settingNotices == nil {
		w.settingNotices = map[string]bool{}
	}
	if w.settingNotices[id] {
		return false
	}
	w.settingNotices[id] = true
	return true
}

func (w *Workspace) publishSettingChange(c store.SettingChange) {
	w.publishSettingChangeIf(c, nil)
}

// A Web commit can finish before another writer but publish after it.
// Check the attachment and claim the mode revision in the same critical
// section as the cache and chat readiness update. No I/O under mu.
func (w *Workspace) publishSettingChangeIf(c store.SettingChange, currentLocked func() bool) {
	w.mu.Lock()
	if (currentLocked != nil && !currentLocked()) ||
		(c.Key == "work-mode" && c.Revision <= w.boardSettings.modeRevision) ||
		!w.firstSettingNoticeLocked(c.ID) {
		w.mu.Unlock()
		return
	}
	var ready chan struct{}
	if c.Key == "work-mode" {
		w.boardSettings.modeRevision = c.Revision
		ready = w.setWorkModeLocked(c.New)
	}
	rt := w.runtime
	w.mu.Unlock()
	if ready != nil {
		w.rebriefWorkMode(c.New, ready)
	}
	text := settingChangeNotice(c)
	w.RecordActivity(hideSettingChangeID(text))
	// The host of an attached window follows a mode change and notes it itself.
	if rt != nil && !(c.Key == "work-mode" && w.attachedWindow()) {
		if inbox, err := openMarshalInbox(rt.ProjectRoot()); err == nil {
			if err = inbox.write(text + "\n"); err != nil {
				w.RecordActivity("Settings notice delivery failed: " + err.Error())
			}
		}
	}
	if c.Key == "work-mode" {
		// The briefing carries the mode. Never send it as an owner turn.
		return
	}
	// Owner commands already have a receipt and the planner can read the
	// audit entry in its inbox. A timed-out chat notice would overwrite the
	// receipt in the Board footer.
	if c.Actor != "owner" {
		w.tellMarshal(text)
	}
}

func readSettingsView(ctx context.Context, st *store.Store, projectID, root string) (settingscatalog.Snapshot, error) {
	return (queryReader{app.NewStoreControlAdapter(nil, st)}).Settings(ctx, control.Settings{ProjectID: projectID, Root: root})
}

func userSettingUsage(key string) (string, bool) {
	if key == settingscatalog.ConsolePreferenceKey {
		return "usage: /marshal settings " + key + " " + settingscatalog.ConsolePreferenceReset + " · user · the status line goes back to its default; S changes it", true
	}
	for _, r := range settingscatalog.UserRows(settingscatalog.Preferences{}, os.Getenv) {
		if r.Key == key {
			values := "on|off"
			if key == "display-theme" {
				values = "default|light|monochrome|high-contrast|no-color"
			}
			if key == settingscatalog.CrashReportsKey {
				values = strings.Join(settingscatalog.CrashReportsValues, "|")
			}
			if key == settingscatalog.CodexHomeKey {
				values = strings.Join(append([]string{settingscatalog.CodexHomeStart}, settingscatalog.CodexHomeLabels()...), "|")
			}
			if choices := settingscatalog.AdapterValues(key); choices != nil {
				values = strings.Join(choices, "|")
			}
			if r.Units != "" {
				values = "number in " + r.Units
			}
			return fmt.Sprintf("usage: /marshal settings %s <%s> · user · %s · %s", key, values, r.Applies, r.Help), true
		}
	}
	return "", false
}

func (w *Workspace) applyUserSetting(key, value, actor string) (string, error) {
	return w.applyUserSettingContext(context.Background(), key, value, actor)
}

func (w *Workspace) applyUserSettingContext(ctx context.Context, key, value, actor string) (string, error) {
	if key == settingscatalog.CodexHomeKey {
		if actor != "owner" {
			return "", errCodexHomeOwnerOnly
		}
		if editionExtreme && w.manualCodexHomeSetting(ctx) {
			label, err := app.ResolveCodexHomeChoice(value)
			if err != nil {
				return "", plainSentence(err.Error(), err)
			}
			value = label
		}
		if w.hostCodexAccount != nil {
			if value == "" {
				return "", app.ErrCodexHomeNotListed
			}
			state, err := w.readHostCodexAccount(ctx, value)
			if err != nil {
				return "", err
			}
			return codexHomeInUseReply(value, state.Label), nil
		}
	}
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		return "", err
	}
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return "", err
	}
	if key == settingscatalog.CodexHomeKey {
		old := settingscatalog.CodexHomePreference(p)
		saved, err := settingscatalog.ApplyCodexHome(path, value, actor, p.Revision)
		if err != nil {
			return "", err
		}
		if c := saved.Changes; len(c) > 0 && old != value {
			last := c[len(c)-1]
			w.publishSettingChange(store.SettingChange{ID: last.ID, Revision: last.Revision, Key: key, Old: old, New: value, Actor: actor, At: last.At, Scope: "user", Applies: "next Codex launch"})
		}
		return w.codexHomeSettingReply(value), nil
	}
	if key == settingscatalog.ConsolePreferenceKey && value != settingscatalog.ConsolePreferenceReset {
		usage, _ := userSettingUsage(key)
		return "", errors.New(usage)
	}
	_, damaged := settingscatalog.ConsolePreferenceFor(p)
	next, err := settingscatalog.ApplyPreference(path, key, value, actor, p.Revision)
	if err != nil {
		return "", err
	}
	c := next.Changes[len(next.Changes)-1]
	if key == settingscatalog.CrashReportsKey {
		w.crashReportsChosen(value)
		w.publishSettingChange(store.SettingChange{ID: c.ID, Revision: c.Revision, Key: c.Key, Old: c.Old, New: c.New, Actor: c.Actor, At: c.At, Scope: "user", Applies: "next crash"})
		return fmt.Sprintf("%s set to %s.", key, value), nil
	}
	if key == settingscatalog.ConsolePreferenceKey {
		w.publishSettingChange(store.SettingChange{ID: c.ID, Revision: c.Revision, Key: c.Key, Old: "saved layout", New: "default layout", Actor: c.Actor, At: c.At, Scope: "user", Applies: "now"})
		if damaged != nil {
			return "The status line is back to its default. The saved one could not be read; a copy is in " + settingscatalog.DamagedConsolePath(path, p.Revision) + ".", nil
		}
		return "The status line is back to its default.", nil
	}
	applies, reply := "next launch", "%s set to %s for the next launch."
	if key == settingscatalog.ReadClaudeLimitsKey {
		applies, reply = "within a few seconds", "%s set to %s. It applies within a few seconds."
	}
	if key == settingscatalog.ClaudeChatServicesKey {
		applies, reply = settingscatalog.ClaudeChatServicesApplies, "%s set to %s. It applies "+settingscatalog.ClaudeChatServicesApplies+"."
	}
	if settingscatalog.AdapterValues(key) != nil {
		applies, reply = settingscatalog.AdapterApplies, "%s set to %s. It applies "+settingscatalog.AdapterApplies+"."
		w.adapterStatus.forget()
	}
	w.publishSettingChange(store.SettingChange{ID: c.ID, Revision: c.Revision, Key: c.Key, Old: c.Old, New: c.New, Actor: c.Actor, At: c.At, Scope: "user", Applies: applies})
	return fmt.Sprintf(reply, key, value), nil
}

func (w *Workspace) manualCodexHomeSetting(ctx context.Context) bool {
	if w.runtime == nil {
		return true
	}
	record, err := w.runtime.Store().GetMarshalSettings(ctx, w.runtime.ProjectID())
	return err == nil && record.Value.EffectiveWorkMode() == marshal.WorkModeManual
}

func projectFileSetting(root, key string) (string, bool) {
	switch key {
	case "notifications":
		return attentionPath(root), true
	case "memory-channel":
		return injectChannelPath(root), true
	case "session-import":
		return filepath.Join(root, ".marshal", "session-import"), true
	}
	return "", false
}

func (w *Workspace) applyFileSetting(key, value, actor string) (string, error) {
	path, _ := projectFileSetting(w.providerRoot(), key)
	if err := statepath.CheckPath(w.providerRoot(), path); err != nil {
		return "", err
	}
	next, err := settingscatalog.WriteScopedPreference(path, key, value, actor)
	if err != nil {
		return "", err
	}
	c := next.Changes[len(next.Changes)-1]
	w.publishSettingChange(store.SettingChange{ID: c.ID, Revision: c.Revision, Key: key, Old: c.Old, New: c.New, Actor: c.Actor, At: c.At, Scope: "project file", Applies: "next chat or launch"})
	return fmt.Sprintf("%s set to %s for this project.", key, value), nil
}

// addSessionSettings reads only workspace memory, and the installed ACP adapters
// from the disk at most every few seconds. Saved choices remain visible
// alongside the approved snapshot and current launch state.
func (w *Workspace) addSessionSettings(view *settingscatalog.Snapshot) {
	w.addAdapterRows(view)
	w.mu.RLock()
	panel := w.state.Marshal
	theme := w.theme
	conformance := w.boardSettings.conformance
	w.mu.RUnlock()
	if panel != nil && panel.run.State != "" && panel.run.State != marshal.Closed {
		runSettings := panel.run.Settings
		runSettings.ReviewPolicy = panel.run.EffectiveReviewPolicy()
		conformanceLocked := conformance.locked && conformance.planID == panel.run.PlanID && conformance.version == panel.run.PlanVersion
		if conformanceLocked {
			runSettings.ReviewPolicy.Conformance = conformance.mode
		}
		for i := range view.Rows {
			r := &view.Rows[i]
			if r.Key == "work-mode" {
				r.Effective = string(runSettings.EffectiveWorkMode())
				r.LockedReason = marshal.ErrWorkModeLocked.Error()
				if marshal.AutoLocked() {
					r.LockedReason = marshal.AutoLockedText
				}
				continue
			}
			if r.Scope != "project" || r.Applies != "next run" {
				continue
			}
			if _, err := settingscatalog.Get(runSettings, r.Key); err == nil {
				r.Effective = settingscatalog.Effective(runSettings, r.Key)
				r.Source = "approved run snapshot"
				r.Applies = "next run"
				if r.Key == "architecture-conformance" && conformanceLocked {
					r.LockedReason = "mandatory architecture obligation on approved binding"
				}
			}
		}
	}
	add := func(key, value, units, scope, source, applies, help string) {
		view.Rows = append(view.Rows, settingscatalog.Row{Key: key, Value: value, Effective: value, Next: value, Units: units, Scope: scope, Source: source, Applies: applies, Help: help})
	}
	if theme != nil {
		add("current-theme", string(theme.Mode), "", "launch", "CLI, environment and saved user default", "this launch", "")
		add("current-animation", fmt.Sprint(theme.AnimationEnabled), "", "launch", "CLI, environment and saved user default", "this launch", "")
	}
	chat := w.v2LiveChat()
	if chat.Live {
		add("current-provider", chat.Provider, "", "launch", "role picker", "chat restart", "")
		model, level, unnamed := chat.Model, chatEffortArg(chat.Args), "provider default"
		if chat.Hosted {
			model, level = chat.runs()
			unnamed = "not known yet"
		}
		add("current-model", firstNonEmpty(model, unnamed), "", "launch", "role picker", "chat restart", "")
		add("current-effort", firstNonEmpty(level, unnamed), "", "launch", "role picker", "chat restart", "")
	}
	add("usage-probes", map[bool]string{true: "suppressed; admission usage unknown", false: "enabled"}[os.Getenv("MARSHAL_NO_USAGE_PROBES") != ""], "", "launch", "environment", "this launch", "Unknown usage does not bypass quota.")
	for _, key := range []string{"MARSHAL_CLOUD_ENDPOINT", "MARSHAL_OPENCODE_DB", "MARSHAL_MCP_BINARY", "MARSHAL_MCP_TOKEN", "MARSHAL_PROPOSAL_MCP_CONFIG", "MARSHAL_PROVIDER_PATH_ONLY", "MARSHAL_CODEX_TRUST_PROFILE"} {
		value := "not configured"
		if os.Getenv(key) != "" {
			value = "configured (redacted)"
		}
		if key == "MARSHAL_CLOUD_ENDPOINT" && os.Getenv(key) == "off" {
			value = "off"
		}
		add(key, value, "", "launch", "environment", "this launch", "Security and transport configuration is read-only here.")
		view.Rows[len(view.Rows)-1].LockedReason = "launch configuration"
	}
}

func (w *Workspace) publishFileSetting(path, key string) {
	p, err := settingscatalog.ReadScopedPreference(path, key)
	if err != nil || len(p.Changes) == 0 {
		return
	}
	c := p.Changes[len(p.Changes)-1]
	w.publishSettingChange(store.SettingChange{ID: c.ID, Revision: c.Revision, Key: c.Key, Old: c.Old, New: c.New, Actor: c.Actor, At: c.At, Scope: "project file", Applies: "next chat or launch"})
}

// configureSettingsCompletion uses the same descriptors as settings validation.
func configureSettingsCompletion(ctx *CompletionContext) {
	ctx.Subcommands["/marshal settings"] = nil
	if ctx.Descriptions == nil {
		ctx.Descriptions = make(map[string]string)
	}
	for _, d := range settingscatalog.Catalogue() {
		ctx.Subcommands["/marshal settings"] = append(ctx.Subcommands["/marshal settings"], d.Key)
		path := "/marshal settings " + d.Key
		ctx.Descriptions[path] = "default: " + d.Default + " · " + d.Applies + " · " + d.Help
		if d.LockReason != "" {
			ctx.Descriptions[path] += " · locked: " + d.LockReason
			continue
		}
		ctx.Subcommands[path] = append([]string(nil), d.Values...)
	}
	for _, r := range settingscatalog.UserRows(settingscatalog.Preferences{}, os.Getenv) {
		ctx.Subcommands["/marshal settings"] = append(ctx.Subcommands["/marshal settings"], r.Key)
	}
	for _, key := range []string{"earlier-session-import", "memory-injection"} {
		if _, ok := projectFileSetting("", key); ok {
			ctx.Subcommands["/marshal settings"] = append(ctx.Subcommands["/marshal settings"], key)
		}
	}
}
