package marshal

import "time"

// LaneActivity is what a worker's own output says it does now. Every part is
// optional: what the provider does not report stays empty and is not shown.
// The texts are one line each and masked.
type LaneActivity struct {
	// Doing is the present step, such as "running go test ./...". DoingSince
	// is nil for a step that the provider reports only when it is over.
	Doing      string     `json:"doing,omitempty"`
	DoingSince *time.Time `json:"doingSince,omitempty"`
	// The worker's own to-do list. TodoTotal is 0 when it keeps none.
	TodoDone  int    `json:"todoDone,omitempty"`
	TodoTotal int    `json:"todoTotal,omitempty"`
	TodoNow   string `json:"todoNow,omitempty"`
	// Helpers is how many sub-agents of the worker run now.
	Helpers int `json:"helpers,omitempty"`
	// Notice is what the provider says about itself: a retry, another model, a
	// warning. RetryAt is when it tries again, nil when it does not say.
	Notice  string     `json:"notice,omitempty"`
	RetryAt *time.Time `json:"retryAt,omitempty"`
	// MayWaitForInput is a running command that has printed nothing for
	// InputHintAfter. Why it is silent is not known.
	MayWaitForInput bool `json:"mayWaitForInput,omitempty"`
}

// InputHintAfter is how long a running command is silent before the lane says
// that it may be waiting for input.
const InputHintAfter = 2 * time.Minute
