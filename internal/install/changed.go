package install

import "context"

// Changed signals that a window has settled something that the others show too:
// the question about a crash, a report that was sent or kept, or an update that
// was put in place. It carries no content; ask Crashed, EarlierReports and
// NewVersion again after it. None of these three signals by itself, so asking
// them does not go round in a circle. The channel is closed when ctx ends.
func (h *Head) Changed(ctx context.Context) <-chan struct{} { return h.bell.Listen(ctx) }
