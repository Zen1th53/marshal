package tui

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func admitTestSetting(t *testing.T, w *Workspace, key, value string, revision int64) webboard.Action {
	t.Helper()
	i := store.WebIntent{ProjectEpoch: webboard.SettingsEpoch(w.webSettingsStateContext(t.Context()).Fence), ProjectID: "project", Owner: "owner", Session: "session", RequestID: "00112233445566778899aabbccddeeff", Digest: key + value, Op: "settings/set", Key: key, Value: value, Revision: revision}
	if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	return webboard.Action{Kind: "cmd", Command: &i, Commit: func(f func() webboard.Result) webboard.Result { return f() }}
}

func checkSettingRefusal(t *testing.T, w *Workspace, a webboard.Action, code, want string) {
	t.Helper()
	i := *a.Command
	result := w.webSetting(a)
	if result.Status != "refused" || result.Text != want {
		t.Fatalf("immediate refusal = %+v, want %q", result, want)
	}
	// The server attempts a generic refusal after the handler returns.
	if _, err := w.store.RefuseWebSetting(t.Context(), i, "writer_refused"); err != nil {
		t.Fatal(err)
	}
	for _, digest := range []string{i.Digest, ""} {
		r, err := w.store.WebReceipt(t.Context(), i.ProjectID, i.Owner, i.RequestID, digest)
		if err != nil || r.Status != "refused" || r.Code != code || r.Result != result.Text ||
			r.RequestID != i.RequestID || r.Revision != i.Revision || len(r.Effects) != 0 {
			t.Fatalf("refusal replay = %+v, %v", r, err)
		}
	}
}

func TestWebSettingValidationRefusal(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"manual-build-minutes", "abc"},
		{"manual-build-minutes", "9999"},
		{"manual-build-minutes", "0"},
		{"rework-limit", "-1"},
		{"cross-review", "invalid"},
		{"design-review", "invalid"},
	} {
		t.Run(tc.key+"/"+tc.value, func(t *testing.T) {
			st, _ := webSettingsTestStore(t)
			w := NewWorkspace(st, "project", "session")
			defer w.Close()
			d, err := settingscatalog.Find(tc.key)
			if err != nil {
				t.Fatal(err)
			}
			value := tc.value
			if _, locked := d.LockedValues["off"]; locked {
				value = "off"
			}
			validation := settingscatalog.Validate(marshal.DefaultSettings(), tc.key, value)
			if validation == nil {
				t.Fatal("expected a catalogue refusal")
			}
			code, want := "invalid_value", validation.Error()
			if _, locked := d.LockedValues[value]; locked || d.LockReason != "" {
				code = "locked"
			} else if tc.key == "cross-review" || tc.key == "design-review" {
				// The unlocked edition quotes the submitted policy.
				want = "The setting value is invalid. Check the value and try again."
			}
			if tc.key == "manual-build-minutes" && !strings.Contains(want, "1 to 1440") {
				t.Fatalf("missing allowed range in %q", want)
			}
			checkSettingRefusal(t, w, admitTestSetting(t, w, tc.key, value, 0), code, want)
			if rec, err := st.GetMarshalSettings(t.Context(), "project"); err != nil || rec.Revision != 0 {
				t.Fatalf("settings after refusal = %+v, %v", rec, err)
			}
			if changes, err := st.MarshalSettingsChanges(t.Context(), "project"); err != nil || len(changes) != 0 {
				t.Fatalf("audit after refusal = %+v, %v", changes, err)
			}
		})
	}
}

func TestWebSettingRejectsStaleRevisionAndLockedKey(t *testing.T) {
	st, _ := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	defer w.Close()
	a := admitTestSetting(t, w, "rework-limit", "5", 0)
	rec, _ := st.GetMarshalSettings(t.Context(), "project")
	rec.Value.ReworkLimit = 3
	if _, err := st.SetMarshalSettings(t.Context(), "project", rec.Value, rec.Revision); err != nil {
		t.Fatal(err)
	}
	checkSettingRefusal(t, w, a, "changed_elsewhere", "The setting changed elsewhere. Refresh and preview again.")
	rec, _ = st.GetMarshalSettings(t.Context(), "project")
	if rec.Value.ReworkLimit != 3 {
		t.Fatal(rec)
	}
	// Locked edition policies and unknown keys never reach a writer capability.
	state := w.webSettingsStateContext(t.Context())
	for _, cap := range state.Capabilities {
		if cap.Op != "settings/set" {
			continue
		}
		keys := []string{cap.Target.ID}
		if cap.Target.ID == settingPinKey {
			// The pin has its own writer. It takes no locked setting either.
			keys = nil
			for _, row := range cap.Values {
				keys = append(keys, pinnedKeys(row)...)
			}
		} else if cap.Target.ID == settingscatalog.ReadClaudeLimitsKey || cap.Target.ID == settingscatalog.ClaudeChatServicesKey ||
			settingscatalog.AdapterValues(cap.Target.ID) != nil || adapterVersionProvider(cap.Target.ID) != "" {
			continue // A user setting with its own writer.
		}
		for _, key := range keys {
			if d, err := settingscatalog.Find(key); err != nil || d.LockReason != "" {
				t.Fatal(key, cap)
			}
		}
	}
	a.Command.RequestID = "10112233445566778899aabbccddeeff"
	a.Command.Key = "cross-review"
	a.Command.Revision = rec.Revision
	if _, err := st.AdmitWebSetting(t.Context(), *a.Command); err != nil {
		t.Fatal(err)
	}
	if r := w.webSetting(a); r.Status != "refused" {
		t.Fatal(r)
	}
}
func TestWebTargetChangeBeforeDequeueRefuses(t *testing.T) {
	st, _ := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	defer w.Close()
	a := admitTestSetting(t, w, "rework-limit", "5", 0)
	w.mu.Lock()
	w.projectID = "other-project"
	w.mu.Unlock()
	if r := w.webAct(a).res; r.Status != "refused" {
		t.Fatal(r)
	}
	rec, _ := st.GetMarshalSettings(t.Context(), "project")
	if rec.Revision != 0 {
		t.Fatal(rec)
	}
}
func TestOldSessionQueueCannotMutateSwitchedProject(t *testing.T) {
	st, _ := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	defer w.Close()
	a := admitTestSetting(t, w, "rework-limit", "5", 0)
	if err := st.FenceWebSettings(t.Context(), "project", "new-session"); err != nil {
		t.Fatal(err)
	}
	checkSettingRefusal(t, w, a, "session_changed", "The authenticated Board session changed before this operation started.")
	rec, _ := st.GetMarshalSettings(context.Background(), "project")
	if rec.Revision != 0 {
		t.Fatal(rec)
	}
}
func TestSettingsKeepsLegacyAndUnwiredOpsOutOfDurableQueue(t *testing.T) {
	st, _ := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	defer w.Close()
	for _, cap := range w.webSettingsStateContext(t.Context()).Capabilities {
		if cap.Op == "team/crash-reports.choose" {
			// The machine-wide crash report preference is offered in every
			// project; its writer is the team action (crash_reports_test.go).
			continue
		}
		if cap.Op != "settings/set" {
			t.Fatal(cap)
		}
		if cap.Target.Kind != "setting" {
			t.Fatal(cap)
		}
	}
	if r := w.webSetting(webboard.Action{Kind: "cmd"}); r.Status != "refused" {
		t.Fatal(r)
	}
	if _, err := st.WebReceipt(t.Context(), "project", "owner", "missing", ""); err == nil {
		t.Fatal("unwired operation created a receipt")
	}
}

func TestWebSettingRefusesChangedProjectEpoch(t *testing.T) {
	st, _ := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	defer w.Close()
	a := admitTestSetting(t, w, "rework-limit", "5", 0)
	w.mu.Lock()
	w.webAuthority++
	w.mu.Unlock()
	if r := w.webSetting(a); r.Status != "refused" {
		t.Fatal(r)
	}
	rec, _ := st.GetMarshalSettings(t.Context(), "project")
	if rec.Revision != 0 {
		t.Fatal(rec)
	}
}

func TestWorkModeSettingsOnBothBoards(t *testing.T) {
	st, w := settingsWorkspace(t)
	ctx := t.Context()
	project := w.runtime.ProjectID()
	capability := func() (webboard.SettingCapability, bool) {
		for _, cap := range w.webSettingsStateContext(t.Context()).Capabilities {
			if cap.Op == "settings/set" && cap.Target.ID == "work-mode" {
				return cap, true
			}
		}
		return webboard.SettingCapability{}, false
	}
	cap, ok := capability()
	if !ok || !slices.Equal(cap.Values, []string{"auto", "manual"}) {
		t.Fatalf("work-mode capability = %+v, %v", cap, ok)
	}
	completion := CompletionContext{Subcommands: map[string][]string{}}
	configureSettingsCompletion(&completion)
	if values := completion.Subcommands["/marshal settings work-mode"]; !slices.Equal(values, []string{"auto", "manual"}) {
		t.Fatalf("work-mode completion = %v", values)
	}
	if top := w.boardV2().Top; !top.ChooseWorkMode || top.WorkMode != "auto" {
		t.Fatalf("first-start mode = %+v", top)
	}
	if _, err := w.marshalSettings(ctx, []string{"work-mode", "auto"}); err != nil {
		t.Fatal(err)
	}
	cap, _ = capability()
	intent := store.WebIntent{ProjectID: project, ProjectEpoch: webboard.SettingsEpoch(w.webSettingsStateContext(t.Context()).Fence),
		Owner: "owner", Session: w.sessionID, RequestID: "00112233445566778899aabbccddeeff", Digest: "setting",
		Op: "settings/set", Key: "work-mode", Value: "manual", Revision: cap.Revision}
	if _, err := st.AdmitWebSetting(ctx, intent); err != nil {
		t.Fatal(err)
	}
	g := model.GoalContract{ID: "goal", SessionID: w.sessionID, ProjectID: w.runtime.ProjectIdentity(),
		DesiredOutcome: "Document the project", Risk: model.R1, AuthoritySource: "owner"}
	if err := st.SaveGoalContract(ctx, g, 0); err != nil {
		t.Fatal(err)
	}
	if _, ok := capability(); ok {
		t.Fatal("browser advertised an editable work mode during a goal")
	}
	if view, err := w.marshalSettings(ctx, nil); err != nil || !strings.Contains(view, marshal.ErrWorkModeLocked.Error()) {
		t.Fatalf("missing work-mode lock reason: %v", err)
	}
	if _, err := w.marshalSettings(ctx, []string{"work-mode", "auto"}); !errors.Is(err, marshal.ErrWorkModeLocked) {
		t.Fatalf("active goal TUI error = %v", err)
	}
	action := webboard.Action{Kind: "cmd", Command: &intent, Commit: func(f func() webboard.Result) webboard.Result { return f() }}
	checkSettingRefusal(t, w, action, "locked", marshal.ErrWorkModeLocked.Error())
	wait, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := w.waitForAutoMode(wait); err != nil {
		t.Fatalf("refused change blocked the current Auto briefing: %v", err)
	}
	if _, err := st.CancelGoalContract(ctx, g.SessionID, g.ID, 1, "Goal ended"); err != nil {
		t.Fatal(err)
	}
	if _, ok := capability(); !ok {
		t.Fatal("work-mode capability did not return after cancellation")
	}
	cap, _ = capability()
	intent.Revision, intent.RequestID = cap.Revision, "112233445566778899aabbccddeeff00"
	if _, err := st.AdmitWebSetting(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if result := w.webSetting(action); result.Status != "done" {
		t.Fatalf("browser mode change = %+v", result)
	}
	if top := w.boardV2().Top; top.ChooseWorkMode || top.WorkMode != "manual" {
		t.Fatalf("saved mode = %+v", top)
	}
	if _, err := w.marshalSettings(ctx, []string{"work-mode", "auto"}); err != nil {
		t.Fatal(err)
	}
}

func TestDiscardStoredDraftUnlocksWorkMode(t *testing.T) {
	st, w := settingsWorkspace(t)
	ctx := t.Context()
	s := w.runtime.Marshal()
	p := plan.ExecutionPlan{
		ID: "plan", ProjectID: s.CanonicalPlanProjectID(), Version: 1, State: plan.StateReady, Mode: plan.ModeStandard,
		Goal: plan.GoalBinding{GoalID: "goal", Revision: 1},
	}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Drafting, Settings: marshal.DefaultSettings()}
	if err := st.SaveMarshalPlanState(ctx, s.ProjectID, "draft", p, 0, run, 0, nil); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.runID, m.service = "draft", s
	m.mu.Unlock()
	if _, err := w.ExecuteCommand(ctx, "/marshal settings work-mode auto"); !errors.Is(err, marshal.ErrWorkModeLocked) {
		t.Fatalf("settings save before discard = %v", err)
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal draft discard stored"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal settings work-mode auto"); err != nil {
		t.Fatalf("settings save after discard = %v", err)
	}
	if current, err := st.GetActivePlan(ctx, p.ProjectID); err != nil || current.State != plan.StateCancelled || current.Version != 2 {
		t.Fatalf("current plan after discard = %+v, %v", current, err)
	}
	if _, err := st.GetPlan(ctx, p.ID, p.Version); err != nil {
		t.Fatalf("original draft was lost: %v", err)
	}
	if _, _, err := st.LatestMarshalRun(ctx, s.ProjectID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("discarded draft still recoverable as latest run: %v", err)
	}
}

// The Web Board's Manual button starts the held chat like the terminal's
// Shift+M, and never types the change into the chat.
func TestWebWorkModeChoiceStartsTheHeldChat(t *testing.T) {
	_, w := settingsWorkspace(t)
	var told []string
	w.draftTell = func(text string) { told = append(told, text) }
	started := make(chan string, 2)
	launchChatAtStartForTest = func(_ *Workspace, root string) { started <- root }
	t.Cleanup(func() { launchChatAtStartForTest = nil })
	w.startChatAfterWorkModeChoice(w.workDir)
	state := w.webSettingsStateContext(t.Context())
	var revision int64
	for _, cap := range state.Capabilities {
		if cap.Op == "settings/set" && cap.Target.ID == "work-mode" {
			revision = cap.Revision
		}
	}
	i := store.WebIntent{ProjectEpoch: webboard.SettingsEpoch(state.Fence), ProjectID: state.ProjectID, Owner: "owner", Session: "session", RequestID: "00112233445566778899aabbccddeef0", Digest: "work-mode-manual", Op: "settings/set", Key: "work-mode", Value: "manual", Revision: revision}
	if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	if r := w.webSetting(webboard.Action{Kind: "cmd", Command: &i, Commit: func(f func() webboard.Result) webboard.Result { return f() }}); r.Status == "refused" {
		t.Fatalf("web work-mode = %+v", r)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the held chat did not start after the Web Board's choice")
	}
	for _, text := range told {
		if strings.Contains(text, "work-mode") {
			t.Fatalf("the change was typed into the chat: %q", text)
		}
	}
}

func webSettingsTestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.db")
	st, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(t.Context(), model.Project{ID: "project", Repository: "repo", DefaultBranch: "main", PackVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, path
}

func TestWebSettingsUsesManualBeforeFirstProbe(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	t.Cleanup(w.Close)
	w.boardSettings.workMode = "manual"
	frame := webboard.FromBoard(w.boardV2())
	for _, row := range frame.Settings.Rows {
		if row.Key == "work-mode" {
			if row.Value != "manual" || row.Effective != "manual" || row.Next != "manual" {
				t.Fatalf("startup mode = %+v", row)
			}
			return
		}
	}
	t.Fatal("missing work mode")
}

func TestWebSettingUnexpectedRefusal(t *testing.T) {
	st, _ := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	defer w.Close()
	// An unknown key is quoted by the catalogue and has no public descriptor.
	a := admitTestSetting(t, w, "/private/example", "secret", 0)
	checkSettingRefusal(t, w, a, "writer_refused", "The Board could not apply this change; refresh and preview again.")
	if rec, err := st.GetMarshalSettings(t.Context(), "project"); err != nil || rec.Revision != 0 {
		t.Fatalf("settings after refusal = %+v, %v", rec, err)
	}
}
