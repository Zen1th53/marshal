//go:build governed

package constitution

import "testing"

// The governed edition's Manual protocol is unchanged by the default
// edition's Manual freedom.
func TestGovernedManualProtocolUnchanged(t *testing.T) {
	if _, err := ManualPlanningProtocol(); err != nil {
		t.Fatal(err)
	}
	if manualPlanningProtocolDigest != "sha256:4f6d5f377f9bb4cc1e3df1074533f167c764e7aaa4334bc7b0b7fb9fdf988771" {
		t.Fatalf("governed Manual protocol digest changed: %s", manualPlanningProtocolDigest)
	}
}
