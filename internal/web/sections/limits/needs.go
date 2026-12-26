package limits

import (
	"context"
	"time"
)

// Needs is what the Limits page needs from outside. It may be nil: then the page
// says that no engine has told anything.
type Needs struct {
	// LimitsFor selects the limit group of the displayed engine and model.
	LimitsFor func(ctx context.Context, engine, model string) ([]Account, error)
	// Limits asks the engines what is left. It may take seconds and is asked when
	// the window opens, after a reply and for a press on "Refresh limits".
	Limits func(ctx context.Context) ([]Account, error)
}

// Account is what one account of an engine has left.
type Account struct {
	Engine string // "claude", "codex", "antigravity" (also as "agy")
	Name   string // tells several accounts apart: a name, or a half hidden address like "abc…@example.org"
	Plan   string
	InUse  bool      // new work goes out with this account
	Read   time.Time // when it was read; zero is now
	Source string    // where the figures come from, in a few words
	Why    string    // one sentence when it could not be read
	Spans  []Span
}

// Span is one window of an allowance.
type Span struct {
	Name   string // in the engine's words, such as "5h limit"
	Used   float64
	Length time.Duration // 0 is not known
	Resets time.Time     // zero is not known
	Model  string        // set when it counts for one model or a group of models only
}
