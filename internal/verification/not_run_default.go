//go:build !governed

package verification

// NotRunBlocks reports whether a check that could not run at all holds back
// review, merge and delivery. The default edition reports it and goes on.
const NotRunBlocks = false
