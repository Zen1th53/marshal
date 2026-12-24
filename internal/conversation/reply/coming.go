package reply

import (
	"slices"

	"github.com/Zen1th53/marshal/internal/conversation/reply/coming"
)

// Saver saves a reply while it comes; see the node coming.
type Saver[T any] struct{ *coming.Saver[T] }

// NewSaver returns a saver that has nothing to save yet.
func NewSaver[T any](save func(T)) Saver[T] { return Saver[T]{coming.New(save)} }

// soFar is what has arrived, as it is to be found when nothing more comes: what the engine
// was doing did not come to its end.
func (r *run) soFar() Result {
	now := r.Result
	now.Parts = slices.Clone(r.Parts)
	for n, p := range now.Parts {
		if p.Activity != nil && p.Activity.State == Started {
			a := *p.Activity
			a.State = Broken
			now.Parts[n].Activity = &a
		}
	}
	now.Parts = keptThoughts(now.Parts)
	return now
}
