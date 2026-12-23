package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestSettingsUpgradeOfAnExistingProject(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("NO_COLOR", "1") // one launch, not a choice
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(ctx, model.Project{ID: "p", Repository: "/synthetic", DefaultBranch: "main", PackVersion: "6.0.0"}); err != nil {
		t.Fatal(err)
	}
	settings := marshal.DefaultSettings()
	settings.ManualBuildMinutes = 45
	rev, err := st.SetMarshalSettingsAs(ctx, "p", settings, 0, "owner")
	if err != nil {
		t.Fatal(err)
	}
	prefs, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	// The default, saved on purpose.
	if _, err := settingscatalog.ApplyPreference(prefs, "thermal-trigger", "90", "owner", 0); err != nil {
		t.Fatal(err)
	}
	// Older releases kept a project preference as one plain line.
	channel, _ := controlProjectFileSetting(root, "memory-channel")
	if err := os.MkdirAll(filepath.Dir(channel), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(channel, []byte("off\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	read := func() (SettingsUpgrade, map[string]SettingStanding) {
		t.Helper()
		up, err := ReadSettingsUpgrade(ctx, st, "p", root)
		if err != nil {
			t.Fatal(err)
		}
		by := map[string]SettingStanding{}
		for _, s := range up.Settings {
			by[s.Key] = s
		}
		return up, by
	}
	up, by := read()
	if up.Revision != rev {
		t.Fatalf("revision %d, want %d", up.Revision, rev)
	}
	for _, want := range []SettingStanding{
		{"manual-build-minutes", settingscatalog.PlaceProject, store.SettingHeldByOwner, store.SettingIntentSet},
		{"rework-limit", settingscatalog.PlaceProject, store.SettingUndecided, store.SettingIntentNone},
		{"thermal-trigger", settingscatalog.PlaceUser, store.SettingHeldByOwner, store.SettingIntentSaved},
		{"display-theme", settingscatalog.PlaceUser, store.SettingUndecided, store.SettingIntentNone},
		{"memory-channel", settingscatalog.PlaceProjectFile, store.SettingHeldByOwner, store.SettingIntentSaved},
	} {
		if by[want.Key] != want {
			t.Errorf("%+v, want %+v", by[want.Key], want)
		}
	}
	for _, r := range settingscatalog.Registry() {
		_, listed := by[r.Key]
		if want := r.Policy.Decider.Automatic() && r.Place != settingscatalog.PlaceShown; listed != want {
			t.Errorf("%s listed: %v, want %v", r.Key, listed, want)
		}
	}
	if !slices.Contains(up.Offer, "rework-limit") || slices.Contains(up.Offer, "manual-build-minutes") || slices.Contains(up.Offer, "display-theme") {
		t.Fatalf("offer: %v", up.Offer)
	}

	// The question comes once; without an answer nothing is handed over.
	if err := st.MarkSettingsOffered(ctx, "p", up.Offer); err != nil {
		t.Fatal(err)
	}
	up, by = read()
	if len(up.Offer) != 0 || by["rework-limit"].Holder != store.SettingUndecided {
		t.Fatalf("after the question: %v, %+v", up.Offer, by["rework-limit"])
	}

	if err := os.WriteFile(prefs, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, by = read(); by["display-theme"].Holder != store.SettingHeldByOwner || by["display-theme"].Reason != store.SettingIntentUnreadable {
		t.Fatalf("an unreadable file: %+v", by["display-theme"])
	}
}
