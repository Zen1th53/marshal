//go:build governed

package constitution

import "testing"

// The governed edition's Manual protocol is unchanged by the default
// edition's Manual freedom.
func TestGovernedManualProtocolUnchanged(t *testing.T) {
	if _, err := ManualPlanningProtocol(); err != nil {
		t.Fatal(err)
	}
	if manualPlanningProtocolDigest != "sha256:3aa2611ece3e304def95028ba625a0537a060aa8a142d6f4ca642a6b79286e31" {
		t.Fatalf("governed Manual protocol digest changed: %s", manualPlanningProtocolDigest)
	}
}
