package web_test

import "testing"

// Work that was accepted counts as what came into the project, in the words of today and in those
// that older lines have. One that failed or was declined does not.
func TestAcceptedWorkCounts(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("activity", "console-activity.js")
	b.run(`globalThis.counts = (text, kind = "merge") => activity.stream({activity: [{id: "1", at: "2026-12-28T20:00:00Z", kind, text}]})[0].merged`)
	b.says(`["The work of “Tea” was accepted into main.", "The work was accepted into main.", "The work of “Tea” was merged into main.", "Accept of “Tea” finished.", "Merge of “Tea” finished."].map(one => counts(one)).join()`, "true,true,true,true,true")
	b.says(`[counts("Accept of “Tea” failed: it was accepted into main before."), counts("Accept of “Tea” has to wait: a question."), counts("Decline of “Tea” finished.", "decline"), counts("The work of “Say that it was accepted into main.” was declined."), counts("Accept of “Tea” started.")].join()`, "false,false,false,false,false")
	b.calm()
}
