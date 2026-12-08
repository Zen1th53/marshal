//go:build governed

package constitution

import "testing"

// The governed edition's Manual protocol is unchanged by the default
// edition's Manual freedom.
func TestGovernedManualProtocolUnchanged(t *testing.T) {
	if _, err := ManualPlanningProtocol(); err != nil {
		t.Fatal(err)
	}
	if manualPlanningProtocolDigest != "sha256:4d3d233d00782c0b2507d342266bc40a809014476502cab3bf7180b972c9c008" {
		t.Fatalf("governed Manual protocol digest changed: %s", manualPlanningProtocolDigest)
	}
}
