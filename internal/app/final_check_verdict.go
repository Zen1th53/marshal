package app

import (
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// finalCheckRefusedError is a final check that ran to its end on the asked
// commit and did not accept it. That is an answer, not a check that stopped.
type finalCheckRefusedError struct {
	head     string
	findings []string
	text     string
	// settled says that nothing else was wrong with the check. Until then it
	// counts as one that gave no answer.
	settled bool
}

func (e *finalCheckRefusedError) Error() string { return e.text }

// finalCheckRefusal is the verdict in cause, nil when the check gave none that
// can be relied on.
func finalCheckRefusal(cause error) *finalCheckRefusedError {
	var e *finalCheckRefusedError
	if errors.As(cause, &e) && e.settled {
		return e
	}
	return nil
}

// reason is the refusal in the owner's words, with what the checker found.
func (e *finalCheckRefusedError) reason() string {
	parts := []string{marshal.VerificationNotAccepted}
	for _, f := range e.findings {
		if f = strings.Join(strings.Fields(f), " "); f == "" {
			continue
		}
		if !strings.ContainsAny(f[len(f)-1:], ".!?") {
			f += "."
		}
		parts = append(parts, f)
	}
	return RedactApprovalText(strings.Join(parts, " "))
}
