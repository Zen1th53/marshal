package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/acpadapter"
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
	if a, ok := acpadapter.Lookup(acpadapter.ID(provider)); ok && !directConnections {
		data["transport"] = "Agent Client Protocol over " + a.Package
		data["range_min"], data["node_min"] = a.MinCLI, a.MinNode
		data["result"] = "qualified"
		line = fmt.Sprintf("Chat: %s %s can chat in Marshal.", provider, version)
		if a.TooOld(version) {
			data["result"], data["reason"] = "refused", "older than "+a.MinCLI
			line = fmt.Sprintf("Chat: %s %s is older than %s; update it before you open its chat.", provider, version, a.MinCLI)
		}
	} else if provider == "claude" {
		r := chattransport.ClaudeRange
		data["transport"] = "claude -p stream-json in/out, --include-partial-messages, --permission-prompt-tool " + chattransport.ClaudePermissionTool
		data["range_min"], data["range_below"] = r.Min, r.Below
		if err := r.Qualify(version); err != nil {
			data["result"], data["reason"] = "refused", err.Error()
			line = fmt.Sprintf("Chat: %s %s is older than %s; update it before you open its chat.", provider, version, r.Min)
		} else {
			data["result"] = "qualified"
			line = fmt.Sprintf("Chat: %s %s can chat in Marshal.", provider, version)
		}
	} else if provider == "codex" {
		data["result"] = "capability-check-required"
		data["transport"] = "exec JSON events v1; exec and resume help checked at launch"
		line = "Chat: codex uses structured chat when the installed CLI advertises exec and resume JSON support."
	} else if provider == "agy" {
		data["result"] = "capability-check-required"
		data["transport"] = "Agent Client Protocol; checked at launch"
		line = "Chat: agy chats in Marshal, like the other engines."
		if hostEdition() == hostEditionGoverned {
			data["result"], data["reason"] = "unsupported", "the governed edition does not start the Marshal's chat on agy yet"
			line = "Chat: with agy as the Marshal, the chat does not start in the governed edition yet."
		}
	} else {
		data["result"], data["reason"] = "unsupported", "no structured chat transport is qualified for this provider"
		line = "Chat: " + providerspec.OpenCodeWorkerOnly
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
