//go:build governed

package constitution

import "testing"

// The governed edition's Manual protocol is unchanged by the default
// edition's Manual freedom.
func TestGovernedManualProtocolUnchanged(t *testing.T) {
	if _, err := ManualPlanningProtocol(); err != nil {
		t.Fatal(err)
	}
	if manualPlanningProtocolDigest != "sha256:248f5df57ef4aa6cdbe1ab7baa2ba777c4448212435cd5d499ce2f03d45ae743" {
		t.Fatalf("governed Manual protocol digest changed: %s", manualPlanningProtocolDigest)
	}
}
