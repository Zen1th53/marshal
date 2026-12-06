//go:build !governed

package proposalmcp

import (
	"slices"
	"testing"
)

// The default edition takes a plain-language order: only its instructions
// are required.
func TestOrderActionKeysPlainLanguage(t *testing.T) {
	required, optional, ok := ProposalActionKeys("order")
	if !ok || !slices.Equal(required, []string{"instructions"}) || len(optional) != 4 {
		t.Fatalf("default edition order keys = %q / %q (%v)", required, optional, ok)
	}
}
