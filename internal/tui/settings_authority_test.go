package tui

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// The terminal refuses the Marshal with the store's own sentence and writes
// nothing. The owner's command for the same setting still works.
func TestTerminalSettingAuthorityIsTheStores(t *testing.T) {
	st, w := settingsWorkspace(t)
	automatic := withAutomaticProposalContext(t.Context())
	values := map[string]string{"work-mode": "manual", "design-review": "required", "codex-enabled": "off", "session-import": "off"}
	if settingscatalog.EditionLabel == "default" {
		for _, key := range []string{"fresh-session-retry-limit", "verification-timeout-seconds", "infra-retry-limit"} {
			values[key] = "1"
			if _, err := w.marshalSettings(automatic, []string{key, "1"}); err == nil || err.Error() != "Only the owner can change safety limits." {
				t.Errorf("%s: %v", key, err)
			}
		}
		values["worker-test-command"] = "make"
	}
	for key, value := range values {
		_, err := w.marshalSettings(automatic, []string{key, value})
		want := store.CheckSettingAuthority("Marshal", key)
		if want == nil || err == nil || err.Error() != want.Error() || !errors.Is(err, settingscatalog.ErrOwnerOnly) {
			t.Errorf("%s: refused with %v, the store says %v", key, err, want)
		}
	}
	if saved, err := st.GetMarshalSettings(t.Context(), w.projectID); err != nil || saved.Revision != 0 {
		t.Fatalf("a refused change was written: %+v, %v", saved, err)
	}
	for _, key := range []string{settingscatalog.MarshalModelKey, settingscatalog.CodexHomeKey} {
		if _, err := w.marshalSettings(automatic, []string{key, "synthetic"}); err == nil {
			t.Errorf("the Marshal changed %s", key)
		}
	}
	for key, value := range values {
		if _, err := w.marshalSettings(t.Context(), []string{key, value}); err != nil {
			t.Errorf("owner %s: %v", key, err)
		}
	}
	// What the Marshal may change is recorded under its own name.
	if _, err := w.marshalSettings(automatic, []string{"rework-limit", "1"}); err != nil {
		t.Fatal(err)
	}
	changes, err := st.MarshalSettingsChanges(t.Context(), w.projectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if (c.Actor == "Marshal") != (c.Key == "rework-limit") {
			t.Errorf("%s recorded for %s", c.Key, c.Actor)
		}
	}
}

func TestOutsideProgramRefusalReadsPlainly(t *testing.T) {
	if settingscatalog.EditionLabel == "governed" {
		t.Skip("this edition has no worker commands")
	}
	_, w := settingsWorkspace(t)
	// sudo and doas are refused when the list is read, the others by the store.
	for _, program := range []string{"doas", "sudo", "pkexec"} {
		line := "/marshal settings worker-allow-commands " + program + " make"
		_, err := NewCommandHandler(w).Handle(t.Context(), line)
		if err == nil {
			t.Fatalf("%s was granted", program)
		}
		if got, want := plainCommandError(line, err), "worker-allow-commands cannot use "+program+". Marshal never uses sudo; run that command yourself."; got != want {
			t.Errorf("answer %q, want %q", got, want)
		}
	}
}
