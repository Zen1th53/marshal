package install

import "context"

// Changed signals that a window has settled something that the others show too:
// the usage count choice, a crash question, a report that was sent or kept, or an update that
// was put in place. It carries no content; ask CountChoice, Crashed, EarlierReports and
// NewVersion again after it. None of these signals by itself, so asking
// them does not go round in a circle. The channel is closed when ctx ends.
func (h *Head) Changed(ctx context.Context) <-chan struct{} { return h.bell.Listen(ctx) }
