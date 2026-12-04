package constitution

import (
	"strings"
	"testing"
)

func TestManualPlanningProtocol(t *testing.T) {
	text, err := ManualPlanningProtocol()
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"/marshal plan", "/marshal architecture", "/marshal tasks", "Each stage stops", "Keep chat informational"} {
		if !strings.Contains(text, rule) {
			t.Errorf("Manual protocol lacks %q", rule)
		}
	}
	if marshalProtocolDigest(text+"changed") == manualPlanningProtocolDigest {
		t.Fatal("an altered Manual protocol matched the digest")
	}
}
