package app

import (
	"errors"
	"strings"
)

// savedBuildEnd is what is kept of a build's error: its reason on one line,
// without secrets. A limit and a review that must come first have their own
// saved cards.
func savedBuildEnd(err error) string {
	var limit *LimitAskError
	var review *ManualReviewWait
	if err == nil || errors.As(err, &limit) || errors.As(err, &review) {
		return ""
	}
	text := err.Error()
	var failure *ManualBuildFailure
	if errors.As(err, &failure) && !strings.Contains(failure.Reason, " was not allowed to ") {
		// What follows the first line is the advice of the moment.
		first, _, _ := strings.Cut(strings.TrimSpace(failure.Reason), "\n")
		text = (&ManualBuildFailure{TaskID: failure.TaskID, Reason: first}).Error()
	}
	return boundedRedacted(text, 1000)
}
