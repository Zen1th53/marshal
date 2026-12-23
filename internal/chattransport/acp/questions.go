package acp

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/askform"
)

// formReply is the answer to a form.
type formReply struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// question serves a request for answers.
func (g *generation) question(id, params json.RawMessage) *rpcError {
	var in struct {
		Mode      string `json:"mode"`
		SessionID string `json:"sessionId"`
		Call      string `json:"toolCallId"`
		Message   string `json:"message"`
		Schema    struct {
			Properties json.RawMessage `json:"properties"`
		} `json:"requestedSchema"`
	}
	if json.Unmarshal(params, &in) != nil || in.Mode != "" && in.Mode != "form" {
		return &rpcError{Code: codeInvalidParams, Message: "only a form can be asked"}
	}
	if !g.ready || in.SessionID != g.id {
		return &rpcError{Code: codeInvalidParams, Message: "unknown session"}
	}
	f, err := askform.Read(in.Message, in.Schema.Properties, g.s.options.OwnAnswer)
	if err != nil {
		return &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	g.closeText(&g.own)
	summary := in.Message
	if strings.TrimSpace(summary) == "" {
		summary = f.Questions[0].Text
	}
	return g.wait(pendingAsk{id: slices.Clone(id), form: f}, chattransport.Observation{Call: in.Call, Questions: f.Questions}, chattransport.PermissionAsk{
		ToolName: "question", Input: slices.Clone(params), Summary: chattransport.OneLine(summary, 160),
	})
}

var _ chattransport.Answerer = (*Session)(nil)
