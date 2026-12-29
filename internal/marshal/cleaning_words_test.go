package marshal

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/project"
)

// Removing a saved copy is advised only where a copy still holds the words, and not for the
// journal of the project, which no removed copy cleans.
func TestTheAdviceAfterACleaningFitsWhatIsLeft(t *testing.T) {
	const advice = "remove the copy under Saved copies"
	journal := project.LeftCopy{Name: "shop", Why: "It could not be written.", Holds: true}
	saved := project.LeftCopy{ID: "one", Name: "shop", Why: "It could not be written.", Holds: true}
	text, lines := saidOfCleaning(project.Cleaned{Left: []project.LeftCopy{journal}}, nil, true)
	if strings.Contains(text, advice) || !strings.Contains(text, "tries again at its next start") {
		t.Errorf("of the journal it says %q", text)
	}
	if len(lines) != 1 || lines[0] != "The journal of shop: It still holds forgotten words. It could not be written." {
		t.Errorf("it names %q", lines)
	}
	if text, _ = saidOfCleaning(project.Cleaned{Left: []project.LeftCopy{journal, saved}}, nil, true); !strings.Contains(text, advice) {
		t.Errorf("of a copy it says %q", text)
	}
}
