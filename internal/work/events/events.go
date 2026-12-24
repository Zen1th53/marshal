package events

import (
	"slices"
	"time"
)

// Entry is one thing that happened.
type Entry struct {
	At    time.Time
	Job   string `json:",omitempty"` // the order it belongs to; empty for a merge and a decline
	What  string
	Run   string `json:",omitempty"`
	Title string `json:",omitempty"`
	Text  string // "started", "finished", "stopped", or "failed: " and a sentence
	Chat  bool   `json:",omitempty"`
}

// most is how many entries are kept.
const most = 200

// Add puts an entry at the end; the oldest ones go.
func Add(all []Entry, one Entry) []Entry {
	all = append(all, one)
	return slices.Clone(all[max(0, len(all)-most):])
}

// Of are the entries of one order, the oldest first.
func Of(all []Entry, job string) (own []Entry) {
	for _, e := range all {
		if job != "" && e.Job == job {
			own = append(own, e)
		}
	}
	return own
}
