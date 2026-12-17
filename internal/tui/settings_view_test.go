package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func settingsWorkspace(t *testing.T) (*store.Store, *Workspace) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// UserConfigDir uses this location on systems that do not use XDG paths.
	// Pass preference paths directly in tests that exercise file failures.
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	w := NewWorkspace(rt.Store(), rt.ProjectID(), "settings-session")
	w.workDir = repo.Path()
	w.AttachRuntime(rt, projectid.ID(rt.ProjectIdentity()))
	t.Cleanup(w.Close)
	return rt.Store(), w
}

func TestWorkerTestCommandSettingsCommand(t *testing.T) {
	st, w := settingsWorkspace(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	command := home + "/vmtest  --paths=/opt/bin:" + home + "/bin --email-address=fixture-address --token=fixture-token"
	out, err := NewCommandHandler(w).Handle(t.Context(), "/marshal settings worker-test-command "+command)
	record, readErr := st.GetMarshalSettings(t.Context(), w.projectID)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if settingscatalog.EditionLabel == "governed" {
		if err == nil || record.Revision != 0 || record.Value.WorkerTestCommand != "" {
			t.Fatalf("governed settings changed: %q, %v, %+v", out, err, record)
		}
		return
	}
	if err != nil || record.Revision != 1 || record.Value.WorkerTestCommand != command {
		t.Fatalf("settings command did not save the prefix: %q, %v, %+v", out, err, record)
	}
	const display = "~/vmtest  --paths=/opt/bin:~/bin --email-address=[redacted] --token=[redacted]"
	terminal, err := NewCommandHandler(w).Handle(t.Context(), "/marshal settings")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := readSettingsView(t.Context(), st, w.projectID, w.providerRoot())
	if err != nil {
		t.Fatal(err)
	}
	frame, err := json.Marshal(webboard.FromBoard(vm.Board{Settings: snapshot}).Settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, surface := range []struct{ name, body string }{
		{"receipt", out}, {"terminal", terminal}, {"Web Board", string(frame)},
	} {
		if !strings.Contains(surface.body, display) {
			t.Errorf("%s missed the masked command", surface.name)
		}
		for _, private := range []string{home, "fixture-address", "fixture-token"} {
			if strings.Contains(surface.body, private) {
				t.Errorf("%s exposed a private fragment", surface.name)
			}
		}
	}

}

func TestWorkerTestCommandClearAndQuotedPath(t *testing.T) {
	st, w := settingsWorkspace(t)
	h := NewCommandHandler(w)
	const prefix = "/marshal settings worker-test-command"
	const quoted = `"/opt/test tools/vmtest" --local`
	for _, input := range []string{"", ` ""`} {
		out, err := h.Handle(t.Context(), prefix+" "+quoted)
		if settingscatalog.EditionLabel == "governed" {
			if err == nil {
				t.Fatal("governed accepted the setting")
			}
			continue
		}
		if err != nil {
			t.Fatal(out, err)
		}
		saved, err := st.GetMarshalSettings(t.Context(), w.projectID)
		if err != nil || saved.Value.WorkerTestCommand != quoted {
			t.Fatal("quoted path was not saved", err)
		}
		if out, err = h.Handle(t.Context(), prefix+input); err != nil {
			t.Fatal(out, err)
		}
		cleared, err := st.GetMarshalSettings(t.Context(), w.projectID)
		if err != nil || cleared.Value.WorkerTestCommand != "" || cleared.Revision != saved.Revision+1 {
			t.Fatal("clear did not persist", err)
		}
	}
}

func TestWorkerTestCommandInboxMasksValues(t *testing.T) {
	_, w := settingsWorkspace(t)
	h := NewCommandHandler(w)
	const prefix = "/marshal settings worker-test-command "
	const fixture = "/home/test-owner/vmtest --email=owner@example.test --token=fixture-value"
	for _, command := range []string{fixture, `""`} {
		_, err := h.Handle(t.Context(), prefix+command)
		if settingscatalog.EditionLabel == "governed" {
			if err == nil {
				t.Fatal("governed accepted the setting")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if settingscatalog.EditionLabel == "governed" {
		return
	}
	inbox, err := openMarshalInbox(w.providerRoot())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(inbox.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[empty] → [configured]", "[configured] → [empty]"} {
		if !strings.Contains(string(data), "worker-test-command changed "+want) {
			t.Fatal("inbox missing masked change", want)
		}
	}
	for _, fragment := range []string{"/home/test-owner", "owner@example.test", "fixture-value"} {
		if strings.Contains(string(data), fragment) {
			t.Fatal("inbox contains a raw command fragment")
		}
	}
}

func TestSettingsViewShowsLocksAndActor(t *testing.T) {
	rows := append(settingscatalog.Rows(marshal.DefaultSettings(), 0), settingscatalog.PolicyRows()...)
	text := formatSettingsView(rows, []store.SettingChange{{Revision: 1, Key: "control", Old: "free", New: "strict", Actor: "Marshal", At: time.Now()}})
	for _, want := range []string{"locked:", "Marshal", "next run", " seconds", "Advanced (the defaults suit most projects):", "About this build:", "Recent changes:"} {
		if !strings.Contains(text, want) {
			t.Fatal(want, text)
		}
	}
}

func TestSettingsMissingValueDoesNotWrite(t *testing.T) {
	st, w := settingsWorkspace(t)
	before, _ := st.GetMarshalSettings(t.Context(), w.projectID)
	for _, key := range []string{"control", "rework-limit", "global-cap", "web-auto-open", "notifications", "memory-channel", "session-import"} {
		out, err := w.marshalSettings(t.Context(), []string{key})
		if err == nil || !strings.Contains(err.Error(), "usage: /marshal settings "+key) {
			t.Fatal(out, err)
		}
	}
	after, _ := st.GetMarshalSettings(t.Context(), w.projectID)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("usage wrote settings")
	}
	changes, _ := st.MarshalSettingsChanges(t.Context(), w.projectID)
	if len(changes) != 0 {
		t.Fatal(changes)
	}
}

func TestCatalogueEveryKeyResolvesStoreOverrideAndFailedWrite(t *testing.T) {
	st, w := settingsWorkspace(t)
	for _, d := range settingscatalog.Catalogue() {
		before, err := st.GetMarshalSettings(t.Context(), w.projectID)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := settingscatalog.Get(before.Value, d.Key)
		if d.LockReason != "" {
			if _, err = w.marshalSettings(t.Context(), []string{d.Key, raw}); err == nil {
				t.Fatal("policy edited", d.Key)
			}
			continue
		}
		value := raw
		if d.Kind == "integer" {
			value = "9"
		}
		if d.Key == "work-mode" {
			value = d.Default
		}
		if d.Key == "control" {
			value = "strict"
		}
		if d.Key == "execution-rights" {
			value = "small-tasks"
		}
		if d.Key == "acceptance-mode" {
			value = "user"
		}
		if d.Key == "failover-order" {
			value = "claude,codex"
		}
		switch d.Key {
		case settingscatalog.WorkerDirsKey:
			value = t.TempDir()
		case settingscatalog.WorkerCommandsKey:
			value = "node, npx"
		}
		if d.Key == "worker-test-command" {
			value = "/opt/test/vmtest --local"
		}
		if _, err = w.marshalSettings(t.Context(), []string{d.Key, value}); err != nil {
			t.Fatal(d.Key, err)
		}
		after, _ := st.GetMarshalSettings(t.Context(), w.projectID)
		got, _ := settingscatalog.Get(after.Value, d.Key)
		if got != value {
			t.Fatal(d.Key, got, value)
		}
		invalid := "invalid"
		switch d.Key {
		case settingscatalog.WorkerDirsKey:
			invalid = t.TempDir() + "/missing"
		case settingscatalog.WorkerCommandsKey:
			invalid = "node;echo"
		}
		if d.Key == "failover-order" {
			invalid = "unknown"
		}
		if d.Key == "worker-test-command" {
			invalid = "vmtest; other-command"
		}
		if d.Key == settingscatalog.MarshalModelKey || strings.HasSuffix(d.Key, "-worker-model") {
			invalid = "bad model!"
		}
		if _, err = w.marshalSettings(t.Context(), []string{d.Key, invalid}); err == nil {
			t.Fatal("invalid accepted", d.Key)
		}
		failed, _ := st.GetMarshalSettings(t.Context(), w.projectID)
		if !reflect.DeepEqual(after, failed) {
			t.Fatal("failed write changed", d.Key)
		}
	}
}

func TestSettingsScopePrecedenceAndFailedWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	p, err := settingscatalog.ApplyPreference(path, "web-auto-open", "on", "owner", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range settingscatalog.UserRows(p, func(string) string { return "0" }) {
		if row.Key == "web-auto-open" && (row.Value != "on" || row.Effective != "off" || row.Source != "launch environment") {
			t.Fatal(row)
		}
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err = os.WriteFile(blocker, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = settingscatalog.ApplyPreference(filepath.Join(blocker, "preferences.json"), "web-auto-open", "off", "owner", 0); err == nil {
		t.Fatal("failed writer succeeded")
	}
	after, err := settingscatalog.ReadPreferences(path)
	if err != nil || !reflect.DeepEqual(after, p) {
		t.Fatal(after, err)
	}
}

func TestAllThreeDefaultsConsumersAgree(t *testing.T) {
	s := marshal.DefaultSettings()
	limits, cap := marshal.EffectiveWorkerLimits(s)
	board := boardmodel.Project(boardmodel.Snapshot{RunID: "run", Run: marshal.Run{Settings: s}}, nil)
	if board.Run.LaneCap != cap {
		t.Fatal(board.Run.LaneCap, cap)
	}
	rows := make(map[string]string)
	for _, row := range settingscatalog.Rows(s, 0) {
		rows[row.Key] = row.Effective
	}
	ready := buildV2Ready(v2MarshalIn{Now: time.Now()})
	workers := ""
	for _, row := range ready.Defaults {
		if row[0] == "workers" {
			workers = row[1]
		}
	}
	if rows["global-cap"] != fmt.Sprint(cap) || !strings.Contains(workers, fmt.Sprintf("total %d", cap)) {
		t.Fatalf("global cap = %d, settings = %s, readiness = %q", cap, rows["global-cap"], workers)
	}
	for provider, limit := range limits {
		if rows[provider+"-limit"] != fmt.Sprint(limit) || !strings.Contains(workers, fmt.Sprintf("%s %d", provider, limit)) {
			t.Fatalf("%s limit = %d, settings = %s, readiness = %q", provider, limit, rows[provider+"-limit"], workers)
		}
	}
}

func TestMarshalSettingAuditReachesHomeQuietly(t *testing.T) {
	st, w := settingsWorkspace(t)
	var delivered []string
	w.draftTell = func(text string) { delivered = append(delivered, text) }
	if err := w.applyMarshalProposal(t.Context(), permission.Request{Kind: "marshal-command", Who: "Marshal", Object: "/marshal settings control strict"}); err != nil {
		t.Fatal(err)
	}
	changes, err := st.MarshalSettingsChanges(t.Context(), w.projectID)
	if err != nil || len(changes) != 1 || changes[0].Actor != "Marshal" {
		t.Fatal(changes, err)
	}
	if len(delivered) != 0 {
		t.Fatalf("quiet setting change generated a chat turn: %v", delivered)
	}
	// Activity shows the owner the sentence and keeps the audit ID hidden.
	b := w.boardV2()
	found := false
	for _, e := range b.Activity {
		if strings.Contains(e.Text, changes[0].ID) {
			t.Fatalf("Activity shows the raw audit id: %q", e.Text)
		}
		if strings.Contains(e.Text, "Settings r") && strings.Contains(e.Text, "control") {
			found = true
		}
	}
	if !found {
		t.Fatal("committed change absent from Activity")
	}
}

func TestSettingsWithoutProjectGivesRecoveryHint(t *testing.T) {
	w := NewWorkspace(nil, "", "settings-session")
	t.Cleanup(w.Close)
	for _, args := range [][]string{nil, {"control", "free"}} {
		if _, err := w.marshalSettings(t.Context(), args); err == nil || !strings.Contains(err.Error(), "reopen") {
			t.Fatalf("settings %v: %v", args, err)
		}
	}
	if _, err := w.marshalSettings(t.Context(), []string{"control"}); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("missing value: %v", err)
	}
}

func TestSettingsReadbackShowsCanonicalValueAndUnits(t *testing.T) {
	_, w := settingsWorkspace(t)
	for _, edit := range []struct{ key, value, want string }{
		{"execution-rights", "none", "execution-rights read-only · project · project · next run"},
		{"plan-wall-seconds", "12", "plan-wall-seconds 12 seconds · project · project · next run"},
	} {
		if _, err := w.marshalSettings(t.Context(), []string{edit.key, edit.value}); err != nil {
			t.Fatal(err)
		}
		out, err := w.marshalSettings(t.Context(), nil)
		if err != nil || !strings.Contains("\n"+out+"\n", "\n"+edit.want+"\n") {
			t.Fatalf("readback: %s %v", out, err)
		}
	}
}

func TestMarshalProposalRefusesWorkMode(t *testing.T) {
	for _, key := range []string{"work-mode", "work_mode"} {
		for _, value := range []string{"auto", "manual"} {
			proposal := fmt.Sprintf(`%s{"action":"setting","key":%q,"value":%q}`, marshalProposalPrefix, key, value)
			if _, err := parseMarshalProposal(proposal); err == nil {
				t.Fatalf("accepted work-mode proposal %s=%s", key, value)
			}
		}
	}
}

func TestSettingsShowStoredGoalBudgets(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	tokens := int64(123)
	w.state.Goal = model.GoalContract{ID: "goal", Revision: 1, BudgetLimits: &model.BudgetLimit{MaxTotalTokens: &tokens}}
	var view settingscatalog.Snapshot
	w.addSessionSettings(&view)
	for _, row := range view.Rows {
		if row.Key == "goal-tokens" && row.Value == "123" && row.Units == "tokens" {
			return
		}
	}
	t.Fatal("stored goal token ceiling is missing from Settings")
}

func TestPlannerNoticeSettingsAnswerAndSessionLabel(t *testing.T) {
	_, w := settingsWorkspace(t)
	w.mu.Lock()
	w.state.SessionMode = "MANUAL"
	w.mu.Unlock()
	w.refreshBoardSettings(t.Context())
	w.draftTell = func(string) { t.Error("settings command queued a chat notice that can replace the owner receipt") }
	w.runCommand(t.Context(), "/marshal settings plan-wall-seconds 0012")
	if got := w.GetUIState().LastOutput; !strings.Contains(got, "plan-wall-seconds set to 12") {
		t.Errorf("settings answer = %q", got)
	}
	if b := w.boardV2(); b.Ready.SessionLabel != "AUTO" || b.Ready.SessionLabel != strings.ToUpper(b.Top.WorkMode) {
		t.Errorf("session label = %q for %q project", b.Ready.SessionLabel, b.Top.WorkMode)
	}
}
