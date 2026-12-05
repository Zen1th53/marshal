package app

import "fmt"

// ProviderNotCheckedError is the admission refusal for work given to a
// provider whose harness has not been checked (or whose check went stale).
// The gate reports this as a reduced-mode outcome with no reason code, so
// without this error the owner saw only "CONST_ALLOWED ()".
type ProviderNotCheckedError struct {
	Provider string
	// Stale is set when a check exists but no longer matches the installed CLI.
	Stale bool
}

func (e *ProviderNotCheckedError) Error() string {
	what := "has not been checked yet"
	if e.Stale {
		what = "needs to be checked again"
	}
	return fmt.Sprintf("%s %s, so the work did not start. Press y on Home to check it, or open Providers (4), pick %s and press v.", e.Provider, what, e.Provider)
}
