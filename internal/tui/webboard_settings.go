package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webSettingsStateContext advertises settings with a ready local writer.
func (w *Workspace) webSettingsStateContext(ctx context.Context) webboard.SettingsState {
	w.mu.RLock()
	project, st := w.settingsProjectLocked(), w.store
	state := webboard.SettingsState{ProjectID: project, Fence: w.webSettingsFenceLocked()}
	w.mu.RUnlock()
	if st == nil {
		return state
	}
	ctx, cancel := context.WithTimeout(ctx, webboard.SettingsReadWait(ctx))
	defer cancel()
	rec, err := st.GetMarshalSettings(ctx, project)
	if err != nil {
		return state
	}
	state.Capabilities = []webboard.SettingCapability{}
	if path, err := settingscatalog.PreferencesPath(); err == nil {
		state.EnableConsole(path, rec.Revision)
	}
	active, activityErr := st.HasActiveGoalOrRun(ctx, project)
	if marshal.AutoLocked() && !w.workModeChoicePending(ctx) {
		active = true // Manual is taken and there is no other mode to choose
	}
	ownProvider := marshalOwnProvider(w.currentMarshalProvider())
	ownEditable := w.webMarshalOwnEditable(ctx, ownProvider)
	workerEditable := w.runtime != nil && w.runtime.Marshal() != nil
	for _, d := range settingscatalog.Catalogue() {
		if d.LockReason != "" || (d.Key == "work-mode" && (active || activityErr != nil)) {
			continue
		}
		if marshalOwnKey(d.Key) {
			// The Marshal's own model and effort are one choice: the Web
			// changes them only together, through the marshal-choice key.
			if ownEditable && d.Key == settingscatalog.MarshalModelKey {
				state.Capabilities = append(state.Capabilities, webboard.SettingCapability{Op: "settings/set", Target: webboard.Target{Kind: "setting", ID: settingscatalog.MarshalChoiceKey}, Revision: rec.Revision, MarshalProvider: ownProvider})
				if target := w.modelRestartTarget(ownProvider); target != "" {
					state.Capabilities = append(state.Capabilities, webboard.SettingCapability{Op: "settings/set", Target: webboard.Target{Kind: "setting", ID: webboard.MarshalRestartKey}, Revision: rec.Revision, MarshalProvider: ownProvider, AttemptID: target})
				}
			}
			// When it cannot be edited the row says why (describeMarshalOwnRows).
			continue
		}
		if settingscatalog.IsWorkerDefaultKey(d.Key) {
			// A worker's model and effort are one choice: the Web changes
			// them only together, through the worker-choice key.
			if provider, isModel := strings.CutSuffix(d.Key, "-worker-model"); isModel && workerEditable {
				state.Capabilities = append(state.Capabilities, webboard.SettingCapability{Op: "settings/set", Target: webboard.Target{Kind: "setting", ID: settingscatalog.WorkerChoiceKey(provider)}, Revision: rec.Revision})
			}
			continue
		}
		state.Capabilities = append(state.Capabilities, webboard.SettingCapability{Op: "settings/set", Target: webboard.Target{Kind: "setting", ID: d.Key}, Revision: rec.Revision, Values: d.Values})
	}
	state.Capabilities = append(state.Capabilities, w.webOwnerSettingCapabilities(rec.Revision)...)
	state.Capabilities = append(state.Capabilities, w.webMarshalEngineCapability(ctx, rec.Revision)...)
	state.Capabilities = append(state.Capabilities, w.webWorkCapabilities(ctx)...)
	state.Capabilities = append(state.Capabilities, w.webTeamCapabilities(ctx)...)
	state.Capabilities = append(state.Capabilities, w.webArchitectureCapabilities(ctx)...)
	state.Capabilities = append(state.Capabilities, w.webMemoryCapabilities()...)
	w.mu.RLock()
	defer w.mu.RUnlock()
	if state.Fence != w.webSettingsFenceLocked() || project != w.settingsProjectLocked() {
		return webboard.SettingsState{ProjectID: w.settingsProjectLocked(), Fence: w.webSettingsFenceLocked()}
	}
	if ctx.Err() != nil {
		// An incomplete read cannot show that an advertised action changed.
		state.Capabilities = nil
	}
	return state
}

// webSetting checks authority at commit time. Neither the browser nor the queue supplies an actor.
func (w *Workspace) webSetting(a webboard.Action) webboard.Result {
	if a.Command == nil || a.Commit == nil {
		return refused("Settings authority is unavailable.")
	}
	i := *a.Command
	if i.Op == "settings/set" && i.Key == settingscatalog.ConsolePreferenceKey {
		res := a.Commit(func() webboard.Result {
			w.mu.RLock()
			// Commit holds the same target lock as runtime replacement.
			// Release the workspace lock before any journal or file I/O.
			st := w.store
			current := st != nil && w.settingsProjectLocked() == i.ProjectID && webboard.SettingsEpoch(w.webSettingsFenceLocked()) == i.ProjectEpoch
			w.mu.RUnlock()
			path, err := settingscatalog.PreferencesPath()
			if err != nil || !current {
				return refused("Console settings are unavailable or the project changed.")
			}
			return webboard.ApplyConsoleEdit(st, path, i)
		})
		if res.Status == "done" {
			w.requestRepaint()
		}
		return res
	}
	if i.Op == "settings/set" && (marshalOwnKey(i.Key) || i.Key == settingscatalog.MarshalChoiceKey || i.Key == webboard.MarshalRestartKey) {
		return w.webMarshalOwnSetting(a, i)
	}
	if i.Op == "settings/set" && settingscatalog.WorkerChoiceProvider(i.Key) != "" {
		return w.webWorkerChoice(a, i)
	}
	if i.Op == "settings/set" && (i.Key == settingscatalog.ReadClaudeLimitsKey || i.Key == settingscatalog.ClaudeChatServicesKey || i.Key == settingscatalog.CodexHomeKey || i.Key == settingPinKey ||
		settingscatalog.AdapterValues(i.Key) != nil || adapterVersionProvider(i.Key) != "") {
		return w.webOwnerSetting(a, i)
	}
	if i.Op == "settings/set" && i.Key == settingscatalog.MarshalEngineKey {
		return w.webMarshalEngine(a, i)
	}
	var changes []store.SettingChange
	var endModeWrite func()
	defer func() {
		if endModeWrite != nil {
			endModeWrite()
		}
	}()
	var st *store.Store
	currentLocked := func() bool {
		return st != nil && w.store == st && w.settingsProjectLocked() == i.ProjectID && webboard.SettingsEpoch(w.webSettingsFenceLocked()) == i.ProjectEpoch
	}
	res := a.Commit(func() webboard.Result {
		ctx := context.Background()
		nextBuild := w.settingAppliesToCurrentManualBuild(ctx, i.Key)
		// Commit fences replacement. Do not hold the input loop's
		// workspace lock while waiting for the database writer.
		w.mu.RLock()
		st = w.store
		current := currentLocked()
		w.mu.RUnlock()
		if !current {
			return refused("The project changed before the setting was applied.")
		}
		if i.Op == "settings/set" && settingscatalog.Canonical(i.Key) == "work-mode" {
			endModeWrite = w.chatBinding.beginModeWrite()
		}
		receipt, committed, err := st.ApplyWebSettingChanges(ctx, i, nextBuild)
		if err != nil {
			failure, writeErr := st.RefuseWebSettingError(ctx, i, err)
			if writeErr != nil {
				return refused("The Board could not record the setting outcome. Refresh before trying again.")
			}
			return refused(failure.Result)
		}
		changes = committed
		w.requestRepaint()
		return webboard.Result{Status: "done", Text: receipt.Result}
	})
	if res.Status == "done" && st != nil {
		for _, c := range changes {
			if c.Key == "work-mode" {
				// Another writer can commit between effect and publication.
				// Only a newer mode change supersedes this briefing.
				if modeChangedAgain(context.Background(), st, i.ProjectID, c) {
					continue
				}
			}
			w.publishSettingChangeIf(c, currentLocked)
		}
	}
	return res
}

// modeChangedAgain reports a newer choice of the work mode than c. Where the
// history cannot be read whole, the mode that is saved now decides.
func modeChangedAgain(ctx context.Context, st interface {
	MarshalSettingsChanges(context.Context, string) ([]store.SettingChange, error)
	GetMarshalSettings(context.Context, string) (store.MarshalRecord[marshal.Settings], error)
}, project string, c store.SettingChange) bool {
	history, err := st.MarshalSettingsChanges(ctx, project)
	if slices.ContainsFunc(history, func(newer store.SettingChange) bool {
		return newer.Key == c.Key && newer.Revision > c.Revision
	}) {
		return true
	}
	if err == nil {
		return false
	}
	now, err := st.GetMarshalSettings(ctx, project)
	return err == nil && string(now.Value.EffectiveWorkMode()) != c.New
}

// webMarshalOwnEditable reports whether the Web Board may edit the Marshal's
// own model and effort now: the Marshal's provider takes such a choice, the
// settings were read, and a new project's work mode is already chosen. It
// asks no provider CLI: the value is checked when it is applied.
func (w *Workspace) webMarshalOwnEditable(ctx context.Context, provider string) bool {
	if w.runtime == nil || w.runtime.Marshal() == nil {
		return false
	}
	return w.marshalOwn(ctx, provider).blocked() == "" && !w.workModeChoicePending(ctx)
}

// webMarshalOwnSetting applies marshal-model or marshal-effort from the Web
// Board through the same writer as /marshal settings and the m picker
// (commitMarshalOwn): the value is checked against what the Marshal's
// provider offers, saved for that provider, and bound to the settings
// revision the page showed. The store's generic web writer knows none of
// that, so these two keys never reach it. The request is journaled like a
// team action: started inside the commit, finished with its receipt.
func (w *Workspace) webMarshalOwnSetting(a webboard.Action, i store.WebIntent) webboard.Result {
	var execute func() webboard.Result
	result := a.Commit(func() webboard.Result {
		w.mu.RLock()
		st := w.store
		current := st != nil && w.settingsProjectLocked() == i.ProjectID && webboard.SettingsEpoch(w.webSettingsFenceLocked()) == i.ProjectEpoch
		w.mu.RUnlock()
		if !current {
			return refused("The project changed before the setting was applied.")
		}
		if err := st.StartWebRequest(context.Background(), i, i.Key); err != nil {
			return refused("The settings journal could not be recorded.")
		}
		execute = func() webboard.Result {
			change := marshalOwnChange{revision: &i.Revision, bindProvider: true}
			var parseErr error
			if i.Key == settingscatalog.MarshalChoiceKey || i.Key == webboard.MarshalRestartKey {
				// One choice: the model and the effort are saved together.
				var modelName, effort string
				modelName, effort, parseErr = settingscatalog.ParseMarshalChoice(i.Value)
				change.model, change.effort = &modelName, &effort
			} else {
				value := strings.TrimSpace(i.Value)
				if strings.EqualFold(value, "default") {
					value = ""
				}
				if settingscatalog.Canonical(i.Key) == settingscatalog.MarshalModelKey {
					change.model = &value
				} else {
					value = strings.ToLower(value)
					change.effort = &value
				}
			}
			var answer string
			revision := i.Revision
			err := parseErr
			if err == nil {
				answer, revision, err = w.commitMarshalOwn(w.workers.context(), i.MarshalProvider, change)
			}
			effect := i.Key
			if err == nil && i.Key == webboard.MarshalRestartKey {
				answer = w.restartForModel(w.workers.context(), i.MarshalProvider, i.AttemptID)
				effect = settingscatalog.MarshalChoiceKey
			}
			receipt := store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Revision: revision, Effects: []string{effect}, Result: answer}
			res := webboard.Result{Status: "done", Text: answer}
			if err != nil {
				// commitMarshalOwn's errors are plain words; the scrub
				// is a second guard.
				text := "Not saved: " + RedactContent(err.Error(), nil) + "."
				receipt = store.WebReceipt{RequestID: i.RequestID, Status: "refused", Code: "refused", Revision: i.Revision, Effects: []string{}, Result: text}
				res = refused(text)
			}
			_ = st.FinishWebRequest(context.Background(), i, receipt)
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

// webWorkerChoice applies a provider's worker model and effort from the Web
// Board as ONE choice: the value is "<model> <effort>", checked against what
// the provider offers like /model <provider> <model> <effort>, and saved in a
// single settings revision bound to the one the page showed. Either both are
// saved or neither. The store's generic writer sets one key at a time, so
// this key never reaches it; the request is journaled like the Marshal's own
// model. The effort default is kept as the built-in default (as /model); only
// none clears it.
func (w *Workspace) webWorkerChoice(a webboard.Action, i store.WebIntent) webboard.Result {
	provider := settingscatalog.WorkerChoiceProvider(i.Key)
	var execute func() webboard.Result
	result := a.Commit(func() webboard.Result {
		w.mu.RLock()
		st := w.store
		current := st != nil && w.settingsProjectLocked() == i.ProjectID && webboard.SettingsEpoch(w.webSettingsFenceLocked()) == i.ProjectEpoch
		w.mu.RUnlock()
		if !current {
			return refused("The project changed before the setting was applied.")
		}
		if err := st.StartWebRequest(context.Background(), i, i.Key); err != nil {
			return refused("The settings journal could not be recorded.")
		}
		execute = func() webboard.Result {
			var answer string
			revision := i.Revision
			modelName, effort, err := settingscatalog.ParseWorkerChoice(i.Value)
			if err == nil {
				bind := i.Revision
				answer, revision, err = w.commitWorkerChoice(w.workers.context(), provider, modelName, effort, &bind)
			}
			receipt := store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Revision: revision, Effects: []string{i.Key}, Result: answer}
			res := webboard.Result{Status: "done", Text: answer}
			if err != nil {
				text := "Not saved: " + RedactContent(err.Error(), nil) + "."
				receipt = store.WebReceipt{RequestID: i.RequestID, Status: "refused", Code: "refused", Revision: i.Revision, Effects: []string{}, Result: text}
				res = refused(text)
			}
			_ = st.FinishWebRequest(context.Background(), i, receipt)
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

func (w *Workspace) webSettingsFenceLocked() string {
	return fmt.Sprintf("%s:%d", w.sessionID, w.webAuthority)
}

func (w *Workspace) lockWebSettingsTarget() func() {
	state := w.webBoard()
	state.mu.Lock()
	srv := state.server
	state.mu.Unlock()
	if srv == nil {
		return func() {}
	}
	return srv.LockSettingsTarget()
}
