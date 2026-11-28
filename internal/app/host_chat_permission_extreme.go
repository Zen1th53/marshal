//go:build !governed

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"time"
)

// ChatPermissionAsker is implemented by the native launch transport.
type ChatPermissionAsker interface {
	Ask(context.Context, chattransport.PermissionAsk) (chattransport.Decision, error)
}

// AnswerBrokerPermission polls the authenticated transport retained by the host.
// Lookup is serialized with revocation; transport I/O remains outside the lock
// so shutdown can close a receiver that is waiting for an owner decision.
func (b *HostBrokers) AnswerBrokerPermission(ctx context.Context, launch MCPLaunch, raw json.RawMessage, pollTimeout time.Duration) (json.RawMessage, error) {
	b.mu.Lock()
	t, ok := b.transports[launch.ID]
	if b.closed || !ok || t.owner != launch.Owner || t.provider != launch.Provider || (launch.Session != "" && t.transport.SessionID() != launch.Session) {
		b.mu.Unlock()
		return nil, errors.New("permission prompt belongs to an inactive launch")
	}
	asker, ok := t.transport.(ChatPermissionAsker)
	b.mu.Unlock()
	if !ok {
		return nil, errors.New("broker transport cannot receive permission prompts")
	}
	return AnswerChatPermission(ctx, asker, raw, pollTimeout)
}

func AnswerChatPermission(ctx context.Context, asker ChatPermissionAsker, raw json.RawMessage, pollTimeout time.Duration) (json.RawMessage, error) {
	var args struct {
		ToolName  string          `json:"tool_name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
	}
	// Lenient on unknown fields: the CLI may add some between versions;
	// only the three read here decide anything.
	if err := json.Unmarshal(raw, &args); err != nil || args.ToolName == "" {
		return nil, errors.New("invalid permission prompt arguments")
	}
	id := args.ToolUseID
	if id == "" {
		sum := sha256.Sum256(append([]byte(args.ToolName+"\x00"), args.Input...))
		id = "input:" + hex.EncodeToString(sum[:8])
	}
	if asker == nil {
		return chattransport.ClaudePermissionResult(nil, chattransport.Decision{Message: "The Board's native Marshal chat is not running."}), nil
	}
	poll, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	d, err := asker.Ask(poll, chattransport.PermissionAsk{ID: id, ToolName: args.ToolName, Input: args.Input})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return json.RawMessage(`{"pending":true}`), nil
		}
		return nil, err
	}
	return chattransport.ClaudePermissionResult(args.Input, d), nil
}
