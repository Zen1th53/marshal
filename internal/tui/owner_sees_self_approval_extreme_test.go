//go:build linux && !governed

package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

// Only the Marshal's own refused architecture acceptance is told to the
// owner this way; a plan the Marshal approves itself shows nothing.
func TestMarshalSelfDecisionKinds(t *testing.T) {
	contract := permission.Request{Kind: "project-contract", Object: "ARCH-self"}
	refused := errors.Join(store.ErrProjectContractInstructionMissing, errors.New("journal settled"))
	if !marshalSelfAcceptRefused(contract, true, refused) {
		t.Fatal("a refused self-acceptance was not recognised")
	}
	for name, ok := range map[string]bool{
		"denied":      marshalSelfAcceptRefused(contract, false, refused),
		"applied":     marshalSelfAcceptRefused(contract, true, nil),
		"other error": marshalSelfAcceptRefused(contract, true, errors.New("conflict")),
		"other kind":  marshalSelfAcceptRefused(permission.Request{Kind: "memory"}, true, refused),
	} {
		if ok {
			t.Errorf("%s read as a refused self-acceptance", name)
		}
	}
}

// The refused attempt shows in the inbox under the architecture gate while
// that revision waits, and in Activity once; a new revision has no warning.
func TestRefusedSelfAcceptanceShowsInTheInbox(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	c := walkContract()
	w.gateContractSource = func(context.Context) (*gateContract, error) { return c, nil }
	w.refreshGates(t.Context())
	w.noteRefusedArchitecture(c.ID, 0)

	// The Web Board's architecture card says it; the terminal's From you
	// sends the owner there.
	if d := w.boardV2().Decision; d == nil || d.Kind != decisionArchitecture || d.SelfApproval == "" {
		t.Fatalf("the architecture card does not say the Marshal tried to accept: %+v", d)
	}
	if text := frameText(w, 200, 40); !strings.Contains(text, "a opens the review in the Web Board") {
		t.Fatalf("From you does not send the owner to the web:\n%s", text)
	}
	if n := w.noteList(); len(n) == 0 || n[0].Text != selfAcceptRefusedNote || n[0].Err {
		t.Fatalf("Activity misses the refused attempt: %+v", n)
	}

	next := *c
	next.Revision, next.Digest = 2, "sha256:next"
	w.gateContractSource = func(context.Context) (*gateContract, error) { return &next, nil }
	w.refreshGates(t.Context())
	for _, g := range w.ownerGates(nil) {
		if g.warning != "" {
			t.Fatalf("a new revision still carries the old warning: %+v", g)
		}
	}
}
