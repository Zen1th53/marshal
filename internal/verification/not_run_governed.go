//go:build governed

package verification

// NotRunBlocks reports whether a check that could not run at all holds back
// review, merge and delivery. The governed edition requires every approved
// check to have run.
const NotRunBlocks = true
