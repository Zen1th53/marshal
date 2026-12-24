//go:build linux

package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func useAdapterStatus(t *testing.T, installed string) {
	t.Helper()
	before := readAdapterStatuses
	t.Cleanup(func() { readAdapterStatuses = before })
	readAdapterStatuses = func() []app.AdapterStatus {
		return []app.AdapterStatus{{Provider: "claude", Name: "Claude Code", Next: "0.119.2"},
			{Provider: "codex", Name: "Codex", Installed: installed, Next: "2.18.0", Runner: "Node.js"}}
	}
}

func adapterSettingsWorkspace(t *testing.T) (*Workspace, []PaletteAction) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	w := emptyBoardWorkspace(t)
	t.Cleanup(func() { v2Cards.Delete(w); w.Close() })
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	view := settingscatalog.Snapshot{Rows: settingscatalog.UserRows(p, func(string) string { return "" })}
	w.addSessionSettings(&view)
	return w, settingRows(view.Rows, nil)
}

func openSetting(t *testing.T, w *Workspace, rows []PaletteAction, key string) string {
	t.Helper()
	for _, row := range rows {
		if row.ID == "settings/"+key {
			w.runPaletteAction(t.Context(), row)
			return ansiCodes.ReplaceAllString(strings.Join(w.palette.Render(120, 36), "\n"), "")
		}
	}
	t.Fatalf("no row for %s", key)
	return ""
}

func (w *Workspace) chooseRow(t *testing.T, title string) {
	t.Helper()
	for range len(w.palette.actions) {
		if a := w.palette.actions[w.palette.Selected()]; a.Title == title {
			action, run := w.palette.HandleKey(KeyEvent{Type: KeyEnter})
			if !run {
				t.Fatalf("Enter on %s does nothing", title)
			}
			w.runPaletteAction(t.Context(), *action)
			return
		}
		w.palette.HandleKey(KeyEvent{Type: KeyDown})
	}
	t.Fatalf("no choice %s", title)
}

// Nothing about an adapter has to be typed: the row opens its choices, and one
// of them is the whole change.
func TestAdapterSettingsAreChosenFromAList(t *testing.T) {
	useAdapterStatus(t, "2.17.0")
	w, rows := adapterSettingsWorkspace(t)
	var ran []string
	before := commandSeen
	t.Cleanup(func() { commandSeen = before })
	commandSeen = func(command string) { ran = append(ran, command) }
	type choice struct{ key, shows, choice string }
	choices := []choice{{settingscatalog.CodexAdapterUpdatesKey, "Follow the ACP registry", settingscatalog.AdapterUpdatesTested}}
	if !settingscatalog.AdapterRequired {
		choices = append(choices, choice{settingscatalog.ClaudeAdapterKey, "Marshal's own connection", "off"},
			choice{settingscatalog.CodexAdapterKey, "Conversations run over the ACP adapter", "off"})
	}
	for _, c := range choices {
		ran = nil
		if shown := openSetting(t, w, rows, c.key); !strings.Contains(shown, c.shows) {
			t.Errorf("%s shows:\n%s", c.key, shown)
		}
		w.chooseRow(t, c.choice)
		if len(ran) != 1 || ran[0] != "/marshal settings "+c.key+" "+c.choice {
			t.Errorf("%s: %q", c.key, ran)
		}
	}
	if text, err := w.applyUserSetting(settingscatalog.CodexAdapterUpdatesKey, settingscatalog.AdapterUpdatesTested, "owner"); err != nil || !strings.Contains(text, settingscatalog.AdapterApplies) {
		t.Errorf("%q %v", text, err)
	}
	_, err := w.applyUserSetting(settingscatalog.CodexAdapterKey, "off", "owner")
	if required := err != nil; required != settingscatalog.AdapterRequired {
		t.Errorf("turning the adapter off: %v", err)
	}
	if usage, _ := userSettingUsage(settingscatalog.CodexAdapterUpdatesKey); !strings.Contains(usage, "<registry|tested>") {
		t.Errorf("usage: %s", usage)
	}
}

func TestAdapterVersionRow(t *testing.T) {
	useAdapterStatus(t, "2.17.0")
	desk := useDesk(t, settingUp)
	w, rows := adapterSettingsWorkspace(t)
	shown := openSetting(t, w, rows, "codex"+adapterVersionRow)
	if !strings.Contains(shown, adapterUpdate) || !strings.Contains(shown, adapterRemove) || strings.Contains(shown, adapterDownload+" ") {
		t.Errorf("the choices are:\n%s", shown)
	}
	for _, row := range rows {
		if row.ID == "settings/codex"+adapterVersionRow && row.cells.value != "2.17.0 on Node.js" {
			t.Errorf("in use: %q", row.cells.value)
		}
		if row.ID == "settings/claude"+adapterVersionRow && row.cells.value != "not installed" {
			t.Errorf("in use: %q", row.cells.value)
		}
	}
	if shown = openSetting(t, w, rows, "claude"+adapterVersionRow); !strings.Contains(shown, adapterDownload) || strings.Contains(shown, adapterRemove) {
		t.Errorf("the choices of one that is not installed are:\n%s", shown)
	}
	openSetting(t, w, rows, "codex"+adapterVersionRow)
	w.chooseRow(t, adapterUpdate)
	waitForCrashReport(t, "the answer", func() bool {
		w.mu.RLock()
		defer w.mu.RUnlock()
		return strings.Contains(w.answer, "A card shows the progress")
	})
	if text, err := w.pressForClientNow(t, hostCardPress{Kind: pressAdapter, Key: "codex", Choice: adapterRemove}); err != nil || !strings.Contains(text, "removed") {
		t.Errorf("%q %v", text, err)
	}
	if got := strings.Join(desk.asked, ", "); got != "fetch codex, remove codex" {
		t.Errorf("asked: %s", got)
	}
	for _, p := range [][2]string{{"codex", "sudo"}, {"agy", adapterUpdate}} {
		if _, err := w.actOnAdapter(t.Context(), p[0], p[1]); err == nil {
			t.Errorf("%v was taken", p)
		}
	}
}

func (w *Workspace) pressForClientNow(t *testing.T, p hostCardPress) (string, error) {
	t.Helper()
	return w.pressNow(t.Context(), p)
}

// The Web Board has the same choices, each as one action of its own.
func TestAdapterSettingsOnTheWeb(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	useAdapterStatus(t, "2.17.0")
	desk := useDesk(t, settingUp)
	w, _ := receiptTestWorkspace(t, "web-adapter-settings")
	n := 0
	act := func(key, value string) webboard.Result {
		t.Helper()
		state := w.webSettingsStateContext(t.Context())
		for _, c := range state.Capabilities {
			if c.Target.ID != key {
				continue
			}
			if !slices.Contains(c.Values, value) {
				t.Errorf("%s offers %v, not %s", key, c.Values, value)
			}
			n++
			i := store.WebIntent{ProjectID: state.ProjectID, ProjectEpoch: webboard.SettingsEpoch(state.Fence), Owner: "owner", Session: "browser",
				RequestID: fmt.Sprintf("00112233445566778899aabbccdd%04d", n), Digest: key + value, Op: c.Op, Key: key, TargetKind: c.Target.Kind, Value: value, Revision: c.Revision}
			if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
				t.Fatal(err)
			}
			return w.webSetting(webboard.Action{Kind: "cmd", Command: &i, Commit: func(effect func() webboard.Result) webboard.Result { return effect() }})
		}
		t.Fatalf("%s is not offered", key)
		return webboard.Result{}
	}
	choices := [][2]string{{settingscatalog.CodexAdapterUpdatesKey, settingscatalog.AdapterUpdatesTested},
		{"codex" + adapterVersionRow, adapterUpdate}, {"codex" + adapterVersionRow, adapterRemove}, {"claude" + adapterVersionRow, adapterDownload}}
	if !settingscatalog.AdapterRequired {
		choices = append(choices, [2]string{settingscatalog.ClaudeAdapterKey, "off"}, [2]string{settingscatalog.CodexAdapterKey, "on"})
	}
	for _, c := range choices {
		if got := act(c[0], c[1]); got.Status != "done" {
			t.Errorf("%v: %+v", c, got)
		}
	}
	if settingscatalog.AdapterWanted("claude") != settingscatalog.AdapterRequired || !settingscatalog.AdapterWanted("codex") || settingscatalog.AdapterFollowsRegistry("codex") {
		t.Error("the choices were not saved")
	}
	if got := strings.Join(desk.asked, ", "); got != "fetch codex, remove codex, fetch claude" {
		t.Errorf("asked: %s", got)
	}
}
