package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestSettingsNameAnOutsideChange(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(ctx, model.Project{ID: "outside", Repository: "/outside", DefaultBranch: "main", PackVersion: "6.0.0"}); err != nil {
		t.Fatal(err)
	}
	user, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settingscatalog.ApplyPreference(user, "display-animation", "off", "owner", 0); err != nil {
		t.Fatal(err)
	}
	edited, err := settingscatalog.ReadPreferences(user)
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(user, `{"revision":1,"values":{"display-animation":"off","display-theme":"light","update-check":"on"},"changes":[{"id":"`+edited.Changes[0].ID+`","key":"display-animation","old":"on","new":"off","actor":"owner","at":"2026-12-10T08:00:00Z","revision":1}]}`)
	// An earlier version's file and one that was edited after Marshal saved it.
	write(filepath.Join(root, statepath.DirName, "notify"), "off\n")
	write(filepath.Join(root, ".marshal", "session-import"), `{"revision":1,"values":{"session-import":"on"},"changes":[{"id":"a1","key":"session-import","old":"on","new":"off","actor":"owner","at":"2026-12-10T08:00:00Z","revision":1}]}`)

	snapshot, err := readControlSettings(ctx, st, "outside", root)
	if err != nil {
		t.Fatal(err)
	}
	const outside = "changed outside Marshal; set it again to confirm it"
	want := map[string][2]string{ // effective value, source
		"display-animation": {"off", "saved user preference"},
		"display-theme":     {"light", outside},
		"update-check":      {"off", "launch environment"},
		"web-auto-open":     {"off", "user default"},
		"notifications":     {"off", "project file or default"},
		"memory-channel":    {"auto", "project file or default"},
		"session-import":    {"on", outside},
	}
	for _, r := range snapshot.Rows {
		if w, ok := want[r.Key]; ok && (r.Effective != w[0] || r.Source != w[1]) {
			t.Errorf("%s: %q from %q, want %q from %q", r.Key, r.Effective, r.Source, w[0], w[1])
		}
		delete(want, r.Key)
	}
	if len(want) != 0 {
		t.Errorf("not shown: %v", want)
	}
	report, err := readSettingsReport(ctx, st, "outside", root)
	if err != nil || !slices.Equal(report.Outside, []string{"display-theme", "session-import"}) {
		t.Errorf("reported %v, %v", report.Outside, err)
	}
}
