package compose

import "github.com/Zen1th53/marshal/internal/conversation/compose/state"

// State returns what the engine has to be told of the project's work before the
// next message, or "" when nothing has changed since it was told last.
func State(told, now string) string { return state.Tell(told, now) }
