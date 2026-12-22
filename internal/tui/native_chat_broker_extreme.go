//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// chatPermissionPoll bounds one broker round trip. The MCP child polls
// again on {"pending":true}, so a decision with no timeout in Board mode
// never meets the transport's own deadline.
var chatPermissionPoll = 20 * time.Second

// newNativeChatTransport returns the provider's transport.
func newNativeChatTransport(provider string) (chattransport.Transport, error) {
	return app.NewNativeChatTransport(provider)
}

// startChatPermissionBroker listens on a private socket for the permission
// tool of the native chat's MCP child and returns the config path that
// child reads. Each ask waits for the operator's inbox decision.
func (w *Workspace) startChatPermissionBroker(root string) (string, func(), error) {
	actual, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", nil, err
	}
	cfg, closeServer, err := proposalmcp.Listen(func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method != "permission_prompt" {
			return nil, errors.New("unknown chat permission method")
		}
		return w.answerChatPermission(ctx, raw)
	})
	if err != nil {
		return "", nil, err
	}
	cfg.Namespace = statepath.DirName
	cfg.ProjectID = w.projectID
	cfg.ProjectRoot = actual
	path, removeConfig, err := proposalmcp.SaveConfig(cfg)
	if err != nil {
		closeServer()
		return "", nil, err
	}
	return path, func() { closeServer(); removeConfig() }, nil
}

// answerChatPermission turns one permission tool call into an ask on the
// live transport and waits, at most one poll, for its decision.
func (w *Workspace) answerChatPermission(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	if w.executionHost != nil {
		w.proposalMCP.mu.Lock()
		lease := w.proposalMCP.active
		if lease == nil || !lease.native || w.validateProposalLease(lease) != nil {
			w.proposalMCP.mu.Unlock()
			return nil, errors.New("permission prompt has no active native launch")
		}
		launch := brokerLaunch(lease)
		w.proposalMCP.mu.Unlock()
		return w.executionHost.Brokers().AnswerBrokerPermission(ctx, launch, raw, chatPermissionPoll)
	}
	return app.AnswerChatPermission(ctx, w.nativeChatAsker(), raw, chatPermissionPoll)
}
