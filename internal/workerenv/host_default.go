//go:build governed

package workerenv

import (
	"os"
	"slices"
)

// HostFiltered reports whether Host filters this edition's worker
// environment.
const HostFiltered = false

// Host leaves the governed edition's worker environment as it was: its
// workers run behind the governed sandbox and credential broker, which own
// what reaches them. It only adds PYTHONDONTWRITEBYTECODE=1.
func Host(env []string) []string {
	if env == nil {
		// nil means the process's own environment; keep it whole.
		env = os.Environ()
	}
	return append(slices.Clone(env), NoBytecode)
}
