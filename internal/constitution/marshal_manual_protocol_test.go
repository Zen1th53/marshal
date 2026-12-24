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
	for _, rule := range []string{"[Build order-1]", "[Open the Web page]", "[Architecture of the project]", "Never tell the owner to type a command", "Each stage stops", "normal coding assistant", "never start the next stage on your own"} {
		if !strings.Contains(text, rule) {
			t.Errorf("Manual protocol lacks %q", rule)
		}
	}
	if marshalProtocolDigest(text+"changed") == manualPlanningProtocolDigest {
		t.Fatal("an altered Manual protocol matched the digest")
	}
}
