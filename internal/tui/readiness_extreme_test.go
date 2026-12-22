//go:build !governed

package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/permission"
)

func TestGuaranteeConfirmationAlwaysGoesToOwner(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	req := permission.Request{Kind: "marshal-command", Object: "/marshal approve", Who: "Marshal", ProposalID: "runtime:approve", OwnerConfirmation: true}
	if w.routeBuildPermission(t.Context(), req) {
		t.Fatal("guarantee card was routed to the Marshal")
	}
}
