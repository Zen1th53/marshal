package tui

import (
	"testing"
)

func TestDevelopmentVersionDefault(t *testing.T) {
	if BuildVersion != "dev" {
		t.Fatalf("local build version = %q, want dev", BuildVersion)
	}
}
