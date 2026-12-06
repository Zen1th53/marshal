package tui

import (
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
)

// generatedRevisionUsesShown bounds the new uses an answer lists.
const generatedRevisionUsesShown = 6

// generatedRevisionAnswer says what happened to the revision Marshal wrote
// from the code, and names the effect for the receipt. Only a registered
// revision changed anything; none of the answers accepts one.
func generatedRevisionAnswer(r app.GeneratedRevision) (text, effect string) {
	const none = "architecture-revision-not-registered"
	switch {
	case r.Registered:
		reason := strings.TrimSpace(r.Contract.RevisionReason)
		return fmt.Sprintf("Revision %d waits for you. %s. Open the architecture map to review it; Accept happens only there.", r.Contract.Revision, strings.TrimSuffix(reason, ".")), "architecture-revision-registered"
	case len(r.NewUses) > 0:
		var uses []string
		for i, use := range r.NewUses {
			if i == generatedRevisionUsesShown {
				uses = append(uses, fmt.Sprintf("and %d more", len(r.NewUses)-generatedRevisionUsesShown))
				break
			}
			at := ""
			if len(use.Sites) > 0 {
				at = fmt.Sprintf(" (%s:%d)", use.Sites[0].File, use.Sites[0].Line)
			}
			uses = append(uses, use.From+" → "+use.To+at)
		}
		return fmt.Sprintf("The code has %d use(s) of another part the accepted architecture does not allow: %s. Marshal does not decide these: allow them in the generated revision, or return the change to the worker. Nothing was registered.",
			len(r.NewUses), strings.Join(uses, "; ")), none
	case !r.Changed:
		return "The accepted architecture already says what the code does. Nothing was registered.", none
	case len(r.Problems) > 0:
		return "The revision written from the code would be refused: " + strings.Join(r.Problems, "; ") + ". Nothing was registered.", none
	}
	return "Another architecture already waits for you: review it first. Nothing was registered.", none
}
