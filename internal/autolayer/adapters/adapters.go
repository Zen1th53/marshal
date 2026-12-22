// Package adapters turns one look at the machine (package detect) and the
// compiled tool cards (package cards) into what a caller may say about a tool:
// whether it is there, which version, where and when that was read, and, for a
// missing tool, the card that says how the user installs it.
//
// A reading that is too old says nothing about now, so it becomes unknown and
// gives no command. The package only computes: it runs nothing and reads no
// file.
package adapters

import (
	"errors"
	"io/fs"
	"os/exec"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/autolayer/cards"
	"github.com/Zen1th53/marshal/internal/autolayer/detect"
)

// MaxAge is how long a look at the machine is trusted. Programs are installed
// and removed while Marshal runs, so a caller that keeps facts looks again
// after this time.
const MaxAge = 10 * time.Minute

// Need is what is known about one tool.
type Need struct {
	Tool  string
	State detect.State
	// Why explains every state but Present.
	Why string
	// Version may be unknown for a tool that is present: it did not answer, or
	// answered in a way this release does not know.
	Version detect.Fact[string]
	// Source is how the tool was looked for, and At when.
	Source string
	At     time.Time
	// Card is filled only for a missing tool.
	Card cards.Card
}

// For says what facts show about a tool at the time now. It reports false for
// a tool that is not in the compiled table.
func For(facts detect.Facts, id string, now time.Time) (Need, bool) {
	specs := detect.Specs()
	i := slices.IndexFunc(specs, func(s detect.Spec) bool { return s.ID == id })
	if i < 0 {
		return Need{}, false
	}
	need := Need{Tool: id, Source: "lookup of " + specs[i].Binary, At: facts.At}
	if specs[i].Fixed != "" {
		need.Source = specs[i].Fixed
	}
	tool, checked := facts.Tool(id)
	switch {
	case !checked || facts.At.IsZero():
		return need.unknown("the tool was not checked"), true
	case facts.At.After(now):
		// The clock was set back, so the age of the reading is not known.
		return need.unknown("the check carries a later time than now"), true
	case now.Sub(facts.At) > MaxAge:
		return need.unknown("the last check is too old"), true
	}
	need.State, need.Why, need.Version = tool.State, tool.Why, tool.Version
	need.Card, _ = cards.For(facts, id)
	return need, true
}

func (n Need) unknown(why string) Need {
	n.State, n.Why = detect.Unknown, why
	n.Version = detect.Fact[string]{Why: why}
	return n
}

// Look adapts a lookup that reports a missing program in its own words to the
// one detect.Host expects. find must have searched everywhere it can when it
// returns an error. A program that was found but may not be used is not
// missing, so those errors are passed on and leave the tool unknown.
func Look(find func(name string) (string, error)) func(name string) (string, error) {
	return func(name string) (string, error) {
		path, err := find(name)
		switch {
		case err == nil:
			return path, nil
		case errors.Is(err, exec.ErrDot), errors.Is(err, fs.ErrPermission):
			return "", err
		default:
			return "", exec.ErrNotFound
		}
	}
}
