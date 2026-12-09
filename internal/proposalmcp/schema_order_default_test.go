//go:build governed

package proposalmcp

import (
	"slices"
	"testing"
)

// The governed edition keeps all five parts of an order required in the
// schema itself.
func TestOrderActionKeysAllRequired(t *testing.T) {
	required, optional, ok := ProposalActionKeys("order")
	if !ok || !slices.Equal(required, []string{"title", "instructions", "acceptance", "files", "check"}) || !slices.Equal(optional, []string{"provider", "model", "effort"}) {
		t.Fatalf("governed order keys = %q / %q (%v)", required, optional, ok)
	}
}
