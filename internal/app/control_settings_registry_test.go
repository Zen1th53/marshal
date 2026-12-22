package app

import (
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// Settings shows rows from the catalogue, the preferences, the project's files
// and the build. Each one is registered, and nothing registered as shown is
// missing. The Console edits its own preference outside Settings.
func TestEveryShownSettingIsRegistered(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(ctx, model.Project{ID: "registry", Repository: "/registry", DefaultBranch: "main", PackVersion: "6.0.0"}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := readControlSettings(ctx, st, "registry", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]settingscatalog.Registration{}
	for _, r := range settingscatalog.Registry() {
		if r.Place != settingscatalog.PlaceStored && r.Place != settingscatalog.PlaceConsole {
			missing[r.Key] = r
		}
	}
	for _, row := range snapshot.Rows {
		if _, ok := missing[row.Key]; !ok {
			t.Errorf("%s is shown twice or is not registered", row.Key)
		}
		delete(missing, row.Key)
	}
	for key := range missing {
		t.Errorf("%s is registered but not shown", key)
	}
}
