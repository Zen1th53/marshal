package vm

import "strings"

// Mark is how one state is shown on every surface: the same shape and the
// same word. A renderer adds colour from its own theme.
type Mark struct {
	Glyph string // one cell
	ASCII string // one byte, for a terminal without these shapes
	Word  string
}

// Sign is the shape for this terminal.
func (m Mark) Sign(ascii bool) string {
	if ascii {
		return m.ASCII
	}
	return m.Glyph
}

// The one table of marks. The page has the same table in console-marks.js.
var (
	MarkQueued      = Mark{"○", "o", "queued"}
	MarkRunning     = Mark{"●", "*", "running"}
	MarkDone        = Mark{"✓", "+", "done"}
	MarkFailed      = Mark{"▲", "x", "failed"}
	MarkNeedsYou    = Mark{"!", "!", "needs you"}
	MarkStopped     = Mark{"■", "#", "stopped"}     // by the owner
	MarkInterrupted = Mark{"■", "#", "interrupted"} // cut off
	MarkUnknown     = Mark{"?", "?", "unknown"}
)

// Marks lists the table in its order.
func Marks() []Mark {
	return []Mark{MarkQueued, MarkRunning, MarkDone, MarkFailed, MarkNeedsYou, MarkStopped, MarkInterrupted, MarkUnknown}
}

// MarkOf finds the mark for a state in the words Marshal's own records use.
// A state it does not know is unknown, never done.
func MarkOf(state string) Mark {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "queued", "todo", "pending", "waiting":
		return MarkQueued
	case "running", "streaming", "current", "working":
		return MarkRunning
	case "done", "complete", "completed":
		return MarkDone
	case "failed", "refused", "timed out":
		return MarkFailed
	case "needs you", "needs-you":
		return MarkNeedsYou
	case "stopped", "stopped by owner", "cancelled", "canceled":
		return MarkStopped
	case "interrupted":
		return MarkInterrupted
	}
	return MarkUnknown
}
