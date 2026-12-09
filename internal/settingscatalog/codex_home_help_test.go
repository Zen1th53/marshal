package settingscatalog

import (
	"strings"
	"testing"
)

func TestCodexHomeHelpMatchesEdition(t *testing.T) {
	switch EditionLabel {
	case "governed":
		if !strings.Contains(CodexHomeHelp, "only the owner can switch") || strings.Contains(CodexHomeHelp, "says so in Activity") {
			t.Fatalf("governed help promises automatic switching: %s", CodexHomeHelp)
		}
	default:
		if !strings.Contains(CodexHomeHelp, "says so in Activity") {
			t.Fatalf("default help omits automatic switching: %s", CodexHomeHelp)
		}
	}
}
