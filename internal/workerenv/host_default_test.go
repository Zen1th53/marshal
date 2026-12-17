//go:build governed

package workerenv

import (
	"os"
	"slices"
	"testing"
)

// The governed edition's worker environment retains inherited entries and adds NoBytecode.
func TestHostUnchangedInGovernedEdition(t *testing.T) {
	if HostFiltered {
		t.Fatal("the governed edition must not filter here")
	}
	if got := Host(plantedEnv); !slices.Equal(got, append(slices.Clone(plantedEnv), NoBytecode)) {
		t.Fatalf("Host changed the governed environment: %v", got)
	}
	if !slices.Equal(Host(nil), append(os.Environ(), NoBytecode)) {
		t.Fatal("Host(nil) must inherit the process environment and add NoBytecode in the governed edition")
	}
}
