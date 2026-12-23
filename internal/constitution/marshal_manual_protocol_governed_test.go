//go:build governed

package constitution

import "testing"

// The governed edition's Manual protocol is unchanged by the default
// edition's Manual freedom.
func TestGovernedManualProtocolUnchanged(t *testing.T) {
	if _, err := ManualPlanningProtocol(); err != nil {
		t.Fatal(err)
	}
	if manualPlanningProtocolDigest != "sha256:f6b34503bd57816126e3427ce7caff9234feab8c7af9bedd4922f7ba4b1821f1" {
		t.Fatalf("governed Manual protocol digest changed: %s", manualPlanningProtocolDigest)
	}
}
