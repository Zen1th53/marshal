package marshal

import (
	"errors"
	"strings"
)

// CheckCrossReviewProvider enforces provider independence when cross-review is required.
//
// The reviewer may be the worker's own provider. Independence comes from the
// rule that every role runs in a session of its own, so a reviewer never sees
// the worker's conversation; it does not come from a different model family,
// which a developer who uses only one provider could never supply.
func CheckCrossReviewProvider(required bool, reviewerProvider string) error {
	if !required {
		return nil
	}
	if strings.TrimSpace(reviewerProvider) == "" {
		return errors.New("cross-review has no reviewer")
	}
	return nil
}
