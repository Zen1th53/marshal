//go:build governed

package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

type proposalMCPState struct{}

func (w *Workspace) prepareProposalMCP(_ context.Context, provider, root string, args, env []string, dir *briefingDir) ([]string, []string, *briefingDir, error) {
	return args, env, dir, nil
}
func (w *Workspace) activateProposalMCP(*activeTmuxAgent) {}
func (w *Workspace) revokeProposalMCP(*activeTmuxAgent)   {}

// retireProposalMCPForResume: this edition has no live proposal lease.
func (w *Workspace) retireProposalMCPForResume(*activeTmuxAgent) {}
func (w *Workspace) closeProposalMCP()                           {}
func (w *Workspace) keepChatLeaseForRestart()                    {}

// chatLaunchBound: this edition has no live proposal launch.
func (w *Workspace) chatLaunchBound(string) bool { return false }
func (w *Workspace) bindProposalMCPRequest(req permission.Request) (permission.Request, error) {
	return req, nil
}
func (w *Workspace) beginProposalMCPApply(req permission.Request) (func(bool, error) error, error) {
	return func(bool, error) error { return nil }, nil
}
func (w *Workspace) staleProposalMCP(id string) bool                  { return false }
func (w *Workspace) settledProposalMCP(permission.Request) bool       { return false }
func (w *Workspace) recoverBoundMCPMemory(store.MarshalProposal) bool { return false }

func (w *Workspace) activateNativeProposalMCP(*briefingDir) {}
func (w *Workspace) revokeNativeProposalMCP(*briefingDir)   {}

// chatAuthorityBound: this edition binds no live lease; a running chat is
// the binding.
func (w *Workspace) chatAuthorityBound() bool { return true }

func (w *Workspace) boardChatAuthorityBound() (bound, known bool) { return true, true }

func (w *Workspace) keepNativeChatForHost() bool { return false }

func (w *Workspace) nativeProposalLaunchID() string { return "" }

func (*Workspace) reconcileArchitectureMCP(context.Context, string) {}
