package marshal

import (
	"regexp"
	"strings"
)

// A runner can exit successfully while reporting skipped or absent tests.
// Match runner summaries and explicit diagnostics, excluding zero skips.
var skippedTest = regexp.MustCompile(`(?im)` +
	`^\s*(?:---\s+)?skip(?:ped)?(?:[ \t]*[:!-][ \t]*(?:[^0\s]|$)|\s*$)|` +
	`\b[1-9][0-9]*\s+(?:tests?\s+)?skipped\b|\bskipped(?:\s*[:=]\s*|\s+)[1-9][0-9]*\b|` +
	`\bskipping (?:the )?(?:browser|playwright|selenium|conditional)\b|` +
	`\b(?:test|checks?|browser|playwright|selenium)\s+(?:(?:was|were)\s+)?(?:skipped|not run|did not run)\b|` +
	`\[no tests to run\]|^#\s*tests\s+0\b|\b(?:ran|running) 0 tests?\b|\bno tests (?:ran|found|collected)\b|#\s+skip\b`)

// Go lists packages without tests alongside packages that passed.
var goNoTests = regexp.MustCompile(`(?i)\[no test files\]`)
var goPassed = regexp.MustCompile(`(?m)^ok[ \t]+\S+[ \t]+(?:[0-9]+(?:\.[0-9]+)?s|\(cached\))(?:\s|$)`)

// CheckSkippedReason is the not-run reason of a check that exited 0 but
// reported skipped or absent tests. It informs the receipt; it never holds
// back a merge (CheckMergeRefusedLine).
const CheckSkippedReason = "conditional check skipped or execution unconfirmed"

// CheckSkipped reports when a zero exit cannot confirm execution.
func (r CommandRecord) CheckSkipped() bool {
	if r.ExitCode != 0 {
		return false
	}
	if skippedTest.MatchString(r.Output) || skippedTest.MatchString(r.Stderr) {
		return true
	}
	if goNoTests.MatchString(r.Output) || goNoTests.MatchString(r.Stderr) {
		return !goPassed.MatchString(r.Output) && !goPassed.MatchString(r.Stderr)
	}
	// A silent shell guard can succeed without entering the test branch.
	cmd := strings.TrimSpace(r.Command)
	return strings.HasPrefix(cmd, "if ") && strings.HasSuffix(strings.TrimSuffix(cmd, ";"), "fi") &&
		!strings.Contains(cmd, "else") && strings.TrimSpace(r.Output) == "" && strings.TrimSpace(r.Stderr) == ""
}

// CheckSkipped pairs a check result with its runtime observation, ignoring
// worker claims and unrelated commands earlier in the transcript.
func (h HandIn) CheckSkipped(i int) bool {
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	if start < 0 {
		return false
	}
	r := h.RuntimeObserved[start+i]
	return r.Command == h.CheckResults[i].Command && r.CheckSkipped()
}
