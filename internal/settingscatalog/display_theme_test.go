package settingscatalog

import (
	"path/filepath"
	"testing"
)

func TestDisplayThemePreferenceAcceptsLight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	rev := int64(0)
	for _, value := range []string{"light", "default", "monochrome", "high-contrast", "no-color"} {
		next, err := ApplyPreference(path, "display-theme", value, "owner", rev)
		if err != nil {
			t.Fatalf("%s: %v", value, err)
		}
		rev = next.Revision
		saved, err := ReadPreferences(path)
		if err != nil || Preference(saved, "display-theme") != value {
			t.Fatalf("saved %q, %v", Preference(saved, "display-theme"), err)
		}
	}
	if _, err := ApplyPreference(path, "display-theme", "sepia", "owner", rev); err == nil {
		t.Fatal("an unknown theme was accepted")
	}
}
