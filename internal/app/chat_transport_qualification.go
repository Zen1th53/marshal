package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// RecordChatTransportQualification retains the transport contract after verification.
func (r *Runtime) RecordChatTransportQualification(ctx context.Context, provider, version, evidence string) (string, error) {
	if spec, ok := providerspec.Lookup(provider); ok {
		provider = spec.ID
	} else {
		provider = ""
	}
	data := map[string]any{"provider": provider, "installed_version": version, "probe_evidence_id": evidence, "source": "harness verify"}
	var line string
	if provider == "claude" {
		r := chattransport.ClaudeRange
		data["transport"] = "claude -p stream-json in/out, --include-partial-messages, --permission-prompt-tool " + chattransport.ClaudePermissionTool
		data["range_min"], data["range_below"] = r.Min, r.Below
		if err := r.Qualify(version); err != nil {
			data["result"], data["reason"] = "refused", err.Error()
			line = fmt.Sprintf("Chat: %s %s is older than %s, so its chat stays in its own pane.", provider, version, r.Min)
		} else {
			data["result"] = "qualified"
			line = fmt.Sprintf("Chat: %s %s can also chat inside the Board.", provider, version)
		}
	} else if provider == "codex" {
		data["result"] = "capability-check-required"
		data["transport"] = "exec JSON events v1; exec and resume help checked at launch"
		line = "Chat: codex uses structured chat when the installed CLI advertises exec and resume JSON support."
	} else {
		data["result"], data["reason"] = "unsupported", "no structured chat transport is qualified for this provider"
		line = "Chat: " + provider + " chats in its own pane beside the Board."
	}
	if r.store == nil {
		return line, errors.New("store unavailable: native chat transport contract not recorded")
	}
	id, err := model.NewID("EVENT-CHAT-TRANSPORT-")
	if err != nil {
		return line, err
	}
	if err := r.store.AppendEvent(ctx, nil, model.Event{ID: id, Type: "CHAT_TRANSPORT_QUALIFIED", ProjectID: r.ProjectID(), Timestamp: time.Now().UTC(), Data: data}); err != nil {
		return line, err
	}
	return line, nil
}
