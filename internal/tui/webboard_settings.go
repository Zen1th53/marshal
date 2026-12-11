package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webSettingsStateContext advertises only project settings with a ready local writer.
func (w *Workspace) webSettingsStateContext(ctx context.Context) webboard.SettingsState {
	w.mu.RLock()
	project, st := w.settingsProjectLocked(), w.store
	state := webboard.SettingsState{ProjectID: project, Fence: w.webSettingsFenceLocked()}
	w.mu.RUnlock()
	if st == nil {
		return state
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	rec, err := st.GetMarshalSettings(ctx, project)
	if err != nil {
		return state
	}
	state.Capabilities = []webboard.SettingCapability{}
	active, activityErr := st.HasActiveGoalOrRun(ctx, project)
	ownProvider := marshalOwnProvider(w.currentMarshalProvider())
	ownEditable := w.webMarshalOwnEditable(ctx, ownProvider)
	for _, d := range settingscatalog.Catalogue() {
		if d.LockReason != "" || (d.Key == "work-mode" && (active || activityErr != nil)) {
			continue
		}
		if marshalOwnKey(d.Key) && !ownEditable {
			// The row says why (describeMarshalOwnRows).
			continue
		}
		cap := webboard.SettingCapability{Op: "settings/set", Target: webboard.Target{Kind: "setting", ID: d.Key}, Revision: rec.Revision, Values: d.Values}
		if marshalOwnKey(d.Key) {
			cap.MarshalProvider = ownProvider
		}
		state.Capabilities = append(state.Capabilities, cap)
	}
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

// webSetting executes on the input loop, with a final authority check around the
// short local transaction. Neither the browser nor the queue supplies an actor.
func (w *Workspace) webSetting(a webboard.Action) webboard.Result {
	if a.Command == nil || a.Commit == nil {
		return refused("Settings authority is unavailable.")
	}
	i := *a.Command
	if i.Op == "settings/set" && marshalOwnKey(i.Key) {
		return w.webMarshalOwnSetting(a, i)
	}
	res := a.Commit(func() webboard.Result {
		ctx := context.Background()
		nextBuild := w.settingAppliesToCurrentManualBuild(ctx, i.Key)
		w.mu.Lock()
		if w.store == nil || w.settingsProjectLocked() != i.ProjectID || webboard.SettingsEpoch(w.webSettingsFenceLocked()) != i.ProjectEpoch {
			w.mu.Unlock()
			return refused("The project changed before the setting was applied.")
		}
		st := w.store
		apply := st.ApplyWebSetting
		if nextBuild {
			apply = st.ApplyWebSettingForManualBuild
		}
		receipt, err := apply(ctx, i)
		if err != nil {
			w.mu.Unlock()
			_, _ = st.RefuseWebSetting(context.Background(), i, "stale_or_locked")
			return refused("The setting changed or is locked; refresh the page.")
		}
		w.mu.Unlock()
		w.requestRepaint()
		return webboard.Result{Status: "done", Text: receipt.Result}
	})
	if res.Status == "done" {
		w.mu.RLock()
		st := w.store
		project := w.settingsProjectLocked()
		w.mu.RUnlock()
		if st != nil && project == i.ProjectID {
			if changes, err := st.MarshalSettingsChanges(context.Background(), project); err == nil {
				for _, c := range changes {
					w.publishSettingChange(c)
				}
			}
		}
	}
	return res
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
			value := strings.TrimSpace(i.Value)
			if strings.EqualFold(value, "default") {
				value = ""
			}
			change := marshalOwnChange{revision: &i.Revision, bindProvider: true}
			if settingscatalog.Canonical(i.Key) == settingscatalog.MarshalModelKey {
				change.model = &value
			} else {
				value = strings.ToLower(value)
				change.effort = &value
			}
			answer, revision, err := w.commitMarshalOwn(w.workers.context(), i.MarshalProvider, change)
			receipt := store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Revision: revision, Effects: []string{i.Key}, Result: answer}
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
