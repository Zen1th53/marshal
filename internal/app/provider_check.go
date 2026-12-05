package app

import (
	"fmt"
	"strings"
)

// ProviderNotCheckedError is the admission refusal for work given to a
// provider whose harness has not been checked (or whose check went stale).
// The gate reports this as a reduced-mode outcome with no reason code, so
// without this error the owner saw only "CONST_ALLOWED ()".
type ProviderNotCheckedError struct {
	Provider string
	// Stale is set when a check exists but no longer matches the installed CLI.
	Stale bool
	// CheckFailed is set when MARSHAL ran the check itself (a Manual build
	// on the owner's order) and the check failed: the reason is its cause.
	CheckFailed error
}

func (e *ProviderNotCheckedError) Error() string {
	if e.CheckFailed != nil {
		cause := plainCheckCause(e.CheckFailed)
		return fmt.Sprintf("%s could not be checked, so the work did not start: %s. Make sure %s is signed in (run %s once in a terminal), then press y on Home to check it again.", e.Provider, cause, e.Provider, e.Provider)
	}
	what := "has not been checked yet"
	if e.Stale {
		what = "needs to be checked again"
	}
	return fmt.Sprintf("%s %s, so the work did not start. Press y on Home to check it, or open Providers (4), pick %s and press v.", e.Provider, what, e.Provider)
}

// plainCheckCause is a failed check's cause in a few words: its first line
// without the error class prefixes and the process diagnostics.
func plainCheckCause(err error) string {
	cause, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	for {
		trimmed := strings.TrimPrefix(strings.TrimPrefix(cause, "unavailable: "), "invalid input: ")
		if trimmed == cause {
			break
		}
		cause = trimmed
	}
	if i := strings.Index(cause, " (exit_code="); i > 0 {
		cause = cause[:i]
	}
	cause = strings.TrimSuffix(strings.TrimSpace(cause), ".")
	if r := []rune(cause); len(r) > 300 {
		cause = string(r[:300]) + "…"
	}
	return cause
}
