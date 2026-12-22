package marshal

import (
	"fmt"
	"time"
)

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

// Words is the activity as short phrases, the present step first. Nothing is
// said about what is not known.
func (a LaneActivity) Words(now time.Time) []string {
	var out []string
	if a.Doing != "" {
		text := a.Doing
		if a.DoingSince != nil {
			if d := now.Sub(*a.DoingSince).Truncate(time.Second); d > 0 {
				text += " · " + d.String()
			}
		}
		out = append(out, text)
	}
	if a.MayWaitForInput {
		out = append(out, "No output for over 2 min; the command may be waiting for input")
	}
	switch {
	case a.RetryAt != nil:
		text := "retrying now"
		if d := a.RetryAt.Sub(now); d > 0 {
			text = "retrying in " + (d + time.Second - 1).Truncate(time.Second).String()
		}
		if a.Notice != "" {
			text += " · " + a.Notice
		}
		out = append(out, text)
	case a.Notice != "":
		out = append(out, a.Notice)
	}
	if a.TodoTotal > 0 {
		text := fmt.Sprintf("%d of %d", a.TodoDone, a.TodoTotal)
		if a.TodoNow != "" {
			text += " · " + a.TodoNow
		} else {
			text += " to-dos done"
		}
		out = append(out, text)
	}
	if a.Helpers == 1 {
		out = append(out, "1 sub-agent")
	} else if a.Helpers > 1 {
		out = append(out, fmt.Sprintf("%d sub-agents", a.Helpers))
	}
	return out
}
