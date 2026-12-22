package tui

import (
	"time"
)

// A provider CLI asks, on its first start in a folder, whether to trust it.
// The owner answers that in the provider's own program: Marshal presses no key
// there and moves no highlight.

// trustWindow is how long after a launch the trust prompt is looked for. It
// goes with the last window that looks for one.
const trustWindow time.Duration = 0
