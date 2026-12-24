package remember

import "github.com/Zen1th53/marshal/internal/memory/remember/past"

// The things that happen to a memory, for the father of this node.
const (
	Proposed    = past.Proposed
	Kept        = past.Kept
	Changed     = past.Changed
	Replaced    = past.Replaced
	BroughtBack = past.BroughtBack
	TakenOver   = past.TakenOver
	FromFile    = past.FromFile
)
