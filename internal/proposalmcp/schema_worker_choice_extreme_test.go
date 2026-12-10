//go:build !governed

package proposalmcp

import "testing"

// A chat order may name its worker: provider, model and effort.
func TestOrderProposalMayNameItsWorker(t *testing.T) {
	for _, valid := range []string{
		`{"action":"order","title":"Add a usage example","instructions":"Add a short usage example to README.md."}`,
		`{"action":"order","title":"Add a usage example","instructions":"Add a short usage example to README.md.","provider":"agy"}`,
		`{"action":"order","title":"Add a usage example","instructions":"Add a short usage example to README.md.","provider":"agy","model":"gemini-4-neon","effort":"high"}`,
	} {
		if err := ValidateProposal([]byte(valid)); err != nil {
			t.Errorf("%s refused: %v", valid, err)
		}
	}
	if err := ValidateProposal([]byte(`{"action":"order","title":"Add a usage example","instructions":"Add a short usage example to README.md.","provider":"agy","speed":"fast"}`)); err == nil {
		t.Error("an order with an unknown field was accepted")
	}
}
