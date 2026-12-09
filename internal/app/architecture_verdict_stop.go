package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// architectureShortfall is one obligation the final architecture check did
// not assess PASS or N/A: what it is in plain words and the checker's reason.
type architectureShortfall struct {
	What, Status, Reason string
}

// architectureNotAcceptedError is a final check whose independent
// architecture review ran and did not accept the integrated result. It is a
// verdict about the code, not a binding problem: a plain retry checks the
// same result again. It still unwraps to ErrReviewPending, so every gate that
// refused on the old error keeps refusing.
type architectureNotAcceptedError struct {
	Outcome    string
	Shortfalls []architectureShortfall
}

// architectureShortfallLimit bounds how many obligations one pause names.
const architectureShortfallLimit = 6

// architectureNotAcceptedNext is what the owner does about it.
const architectureNotAcceptedNext = "Fix the code for these points, or, if a rule is wrong, change it in the architecture (press a) and accept it; press Enter only to check the same result again."

func (e *architectureNotAcceptedError) Error() string {
	return fmt.Sprintf("%s: architecture compatibility review outcome %q; every contract obligation must be assessed PASS or N/A", projectcontext.ErrReviewPending.Error(), e.Outcome)
}

func (e *architectureNotAcceptedError) Unwrap() error { return projectcontext.ErrReviewPending }

// StopReason says which obligations were not accepted and why.
func (e *architectureNotAcceptedError) StopReason() (string, string) {
	reason := marshal.VerificationNotAccepted
	if len(e.Shortfalls) == 0 {
		reason += " The architecture check did not accept the integrated code."
	}
	for i, s := range e.Shortfalls {
		if i == architectureShortfallLimit {
			reason += fmt.Sprintf(" And %d more.", len(e.Shortfalls)-i)
			break
		}
		why := strings.TrimRight(strings.Join(strings.Fields(s.Reason), " "), ".")
		if why == "" {
			why = "the independent check could not confirm it"
		}
		reason += " Not accepted: " + clipShortfall(s.What) + " — " + clipShortfall(why) + "."
	}
	return reason, architectureNotAcceptedNext
}

// architectureObligationText names one architecture-review obligation in the
// owner's words, using the accepted contract the review was bound to.
func architectureObligationText(c projectcontext.Contract, id string) string {
	kind, rest, _ := strings.Cut(id, ":")
	index := func(list []string) (string, bool) {
		n, err := strconv.Atoi(rest)
		if err != nil || n < 0 || n >= len(list) {
			return "", false
		}
		return list[n], true
	}
	switch kind {
	case "invariant":
		if text, ok := index(c.Invariants); ok {
			return "the architecture rule \"" + text + "\""
		}
	case "prohibited":
		if text, ok := index(c.ProhibitedChanges); ok {
			return "the prohibited change \"" + text + "\""
		}
	case "component":
		return "the component " + rest
	case "memory":
		return "the confirmed memory record " + rest
	case "task":
		return "the task " + rest
	case "purpose":
		return "the project's purpose"
	case "goal":
		return "the goal (" + rest + ")"
	}
	return id
}
