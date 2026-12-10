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
	if !ok || !slices.Equal(required, []string{"instructions"}) || !slices.Equal(optional, []string{"title", "acceptance", "files", "check", "provider", "model", "effort"}) {
		t.Fatalf("default edition order keys = %q / %q (%v)", required, optional, ok)
	}
}
