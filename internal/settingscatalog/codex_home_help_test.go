package settingscatalog

import (
	"strings"
	"testing"
)

func TestCodexHomeHelpMatchesEdition(t *testing.T) {
	switch EditionLabel {
	case "governed":
		if !strings.Contains(CodexHomeHelp, "only the owner can switch") || strings.Contains(CodexHomeHelp, "never switches by itself") {
			t.Fatalf("governed help promises the switch question: %s", CodexHomeHelp)
		}
	default:
		if !strings.Contains(CodexHomeHelp, "never switches by itself") {
			t.Fatalf("default help does not say the owner decides the switch: %s", CodexHomeHelp)
		}
	}
}
