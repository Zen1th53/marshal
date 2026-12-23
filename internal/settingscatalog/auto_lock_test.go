package settingscatalog

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestAutoIsLockedInTheCatalogue(t *testing.T) {
	t.Cleanup(marshal.SetAutoOpenForTests(false))
	d, err := Find("work-mode")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.Values, []string{"manual"}) || d.Default != "manual" ||
		d.LockedValues["auto"]+"." != marshal.AutoLockedText {
		t.Fatalf("work mode offers %v, default %q, locked %v", d.Values, d.Default, d.LockedValues)
	}
	saved := marshal.DefaultSettings()
	saved.WorkMode = marshal.WorkModeAuto
	if _, err := Apply(saved, "work-mode", "auto"); !errors.Is(err, marshal.ErrAutoLocked) {
		t.Fatalf("auto was answered with %v", err)
	}
	if next, err := Apply(saved, "work-mode", "manual"); err != nil || next.WorkMode != marshal.WorkModeManual {
		t.Fatalf("manual gave %q, %v", next.WorkMode, err)
	}
	if got := Effective(saved, "work-mode"); got != "manual" {
		t.Fatalf("a saved Auto is shown as %q", got)
	}
	if !strings.Contains(marshal.AutoLockedText, "soon") {
		t.Fatal("the sentence does not say soon")
	}
}
