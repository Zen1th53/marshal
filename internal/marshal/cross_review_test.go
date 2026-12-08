package marshal

import "testing"

func TestCrossReviewNeedsAReviewerNotAnotherProvider(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		if err := CheckCrossReviewProvider(true, provider); err != nil {
			t.Fatalf("refused reviewer %q: %v", provider, err)
		}
	}
	for _, provider := range []string{"", "  "} {
		if err := CheckCrossReviewProvider(true, provider); err == nil {
			t.Fatalf("accepted missing reviewer %q", provider)
		}
	}
	if err := CheckCrossReviewProvider(false, ""); err != nil {
		t.Fatalf("refused optional review: %v", err)
	}
}
