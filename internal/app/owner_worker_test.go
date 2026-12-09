package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The not-checked notice names the provider that builds the task (the
// task's worker in the run admission judged), says whose choice it is, that
// the build needs nothing more, and how to check it.
func TestNotCheckedNoticeNamesTheProviderThatBuilds(t *testing.T) {
	run := marshal.Run{Tasks: []marshal.Task{
		{PlanTaskID: "order-1", Worker: "agy", OwnerWorker: "agy"},
		{PlanTaskID: "order-2", Worker: "claude-code"},
	}}
	note := uncheckedManualWorkerNote(run, "order-1", constitution.RuntimeState{HarnessGovernance: constitution.GovernanceUnverified})
	for _, want := range []string{"order-1 builds with agy (the provider you gave this task)", "has not been checked by MARSHAL", "needs nothing more from you", "open Providers (4), pick agy and press v"} {
		if !strings.Contains(note, want) {
			t.Fatalf("notice %q lacks %q", note, want)
		}
	}
	if strings.Contains(note, "claude") || strings.Contains(note, "codex") {
		t.Fatalf("notice %q names a provider that does not build the task", note)
	}
	// A worker nobody chose is named plainly, by its provider name.
	note = uncheckedManualWorkerNote(run, "order-2", constitution.RuntimeState{HarnessGovernance: constitution.GovernanceDegraded})
	if !strings.Contains(note, "order-2 builds with claude, which was checked for another version or its check expired") ||
		!strings.Contains(note, "pick claude and press v") || strings.Contains(note, "you gave this task") || strings.Contains(note, "agy") {
		t.Fatalf("notice %q; want claude named as the builder, with no owner's choice", note)
	}
}

// The refusal of a build whose provider the owner chose gives the reason,
// says the task was not moved, and names the providers that can run it.
func TestOwnerWorkerRefusalGivesTheReasonAndTheChoices(t *testing.T) {
	err := &OwnerWorkerError{Task: "order-1", Provider: "antigravity", Reason: "is not signed in", Choices: []string{"codex", "claude"}}
	text := err.Error()
	for _, want := range []string{"task order-1 was not started", "You gave task order-1 to agy, and agy is not signed in.", "MARSHAL did not move it.", "/marshal reassign order-1 codex", "also usable: claude"} {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal %q lacks %q", text, want)
		}
	}
	none := &OwnerWorkerError{Task: "order-1", Provider: "agy", Reason: "has no limit left for gemini-4-neon-high"}
	if text := none.Error(); !strings.Contains(text, "agy has no limit left for gemini-4-neon-high.") || !strings.Contains(text, "No other provider can run it now.") || strings.Contains(text, "/marshal reassign") {
		t.Fatalf("refusal with no choice = %q", text)
	}
	if !ownerChoseWorker(marshal.Task{Worker: "agy", OwnerWorker: "agy"}) || ownerChoseWorker(marshal.Task{Worker: "claude", OwnerWorker: "agy"}) || ownerChoseWorker(marshal.Task{Worker: "agy"}) {
		t.Fatal("the owner's choice holds only while it names the task's worker")
	}
}
