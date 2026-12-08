package tui

import (
	"testing"
)

func TestCapabilityRegistryFullParity(t *testing.T) {
	reg := GlobalRegistry
	if reg == nil {
		t.Fatalf("GlobalRegistry is nil")
	}

	report := reg.AuditParity()

	// Verify ZERO CLI-only remaining
	if report.CLIOnlyRemaining != 0 {
		t.Errorf("expected 0 CLI-only remaining, got %d", report.CLIOnlyRemaining)
	}

	// Verify all 100 mapped to TUI
	if report.TUIMappedCount != report.TotalCapabilities {
		t.Errorf("expected all %d capabilities mapped to TUI, got %d", report.TotalCapabilities, report.TUIMappedCount)
	}

	// Output formatted report
	formatted := reg.FormatAuditReport()
	t.Logf("\n%s", formatted)

	// Hidden capabilities still count in the audit.
	listed := make(map[string]bool)
	for _, action := range reg.ToPaletteActions() {
		listed[action.ID] = true
	}
	for _, cap := range reg.All() {
		if want := cap.PalettePath != ""; listed[cap.ID] != want {
			t.Errorf("palette lists %s = %t, want %t", cap.ID, listed[cap.ID], want)
		}
	}

	// Test specific lookups
	doctor, ok := reg.Get("doctor.run")
	if !ok || doctor.TUISurface != "/doctor" {
		t.Errorf("expected doctor.run capability, got ok=%v, cap=%+v", ok, doctor)
	}
}
