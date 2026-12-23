//go:build linux && !governed

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
)

// With source in the project and nothing accepted or waiting, opening the
// architecture shows Marshal's own structure draft at once: no model turn
// runs, the draft is the pending decision of the live chat, and the Marshal
// is asked to name its parts, not to send a summary.
func TestArchitectureWithoutContractOpensTheStructureDraft(t *testing.T) {
	w, l, _ := liveMCPFixture(t)
	root := w.runtime.ProjectRoot()
	for name, text := range map[string]string{
		"go.mod":         "module example.com/shop\n\ngo 1.22\n",
		"main.go":        "package main\n\nimport \"example.com/shop/store\"\n\nfunc main() { store.Open() }\n",
		"store/store.go": "package store\n\nfunc Open() {}\n",
	} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "model-turn")
	for _, name := range []string{"codex", "claude"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\ntouch "+marker+"\nexit 3\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ownerCtx, err := w.marshalOperationOwnerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The product opens a review only after marking that one is starting. The
	// new draft's card then joins it instead of preparing a second review.
	m := w.marshalSession()
	m.mu.Lock()
	m.architectureStarting = true
	m.mu.Unlock()
	session, err := w.startArchitectureReviewSession(ownerCtx, w.runtime, "codex", "")
	if err != nil || session == nil {
		t.Fatalf("session %v, err %v", session, err)
	}
	defer session.Close()
	pending, found, err := w.store.ReadPendingProjectContract(t.Context(), w.runtime.ProjectContractBinding(), l.id)
	if err != nil || !found || session.SourceContractDigest != pending.Digest {
		t.Fatalf("pending = %+v %v %v, session built from %s", pending, found, err, session.SourceContractDigest)
	}
	if !archconform.StructureOnly(pending.Contract) || len(pending.Contract.Components) < 2 || pending.Contract.Compiled == nil {
		t.Fatalf("pending contract = %+v", pending.Contract)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a model turn ran to draft the structure")
	}
	named, summary := 0, 0
	sent := sentToChat(t, w, 1)
	for _, text := range sent {
		switch text {
		case structureNamingNudge:
			named++
		case projectSummaryRequest:
			summary++
		}
	}
	if named != 1 || summary != 0 {
		t.Fatalf("named %d, summary %d: %q", named, summary, sent)
	}
	inbox, err := os.ReadFile(filepath.Join(root, marshalInboxFile))
	if err != nil || !strings.Contains(string(inbox), "## architecture structure draft") || !strings.Contains(string(inbox), `"paths":["store"]`) {
		t.Fatalf("inbox = %q %v", inbox, err)
	}
}
