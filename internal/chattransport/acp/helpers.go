package acp

import (
	"encoding/json"
	"slices"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	maxHelpers = 64  // helpers remembered at one time
	maxEarly   = 100 // steps of a helper that wait for the call that made it
)

// Helpers is how a provider reports its sub-agents. The protocol has no words
// for them. A helper is a session of its own, and what it does arrives in one
// of two forms: as an update of the conversation that is marked in its _meta,
// or in a notification of the provider's own.
type Helpers struct {
	// Capability, when set, is the name in the _meta of Marshal's own
	// capabilities that asks for the notifications.
	Capability string
	// Method is the notification: {rootSessionId, childSessionId, title, type}
	// with an update, or with a status.
	Method string
	// Mark is the name in the _meta of an update or a permission request that
	// holds the helper's {id, title}.
	Mark string
	// Made returns the session of the helper that a tool call started or went
	// on with, or "".
	Made func(tool string, input, output json.RawMessage) string
}

// helper is one sub-agent.
type helper struct {
	voice
	child string // its session
	early []chattransport.Observation
	chattransport.Helper
}

type childSession struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// childIn returns the helper that an update or a tool call is marked with.
func (g *generation) childIn(raw json.RawMessage) (childSession, bool) {
	h := g.s.options.Helpers
	if h == nil || h.Mark == "" {
		return childSession{}, false
	}
	var in struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	var child childSession
	if json.Unmarshal(raw, &in) != nil || json.Unmarshal(in.Meta[h.Mark], &child) != nil {
		return childSession{}, false
	}
	return child, child.ID != "" && child.ID != g.id
}

// helper returns the helper of a session and remembers a new one.
func (g *generation) helper(child childSession) *helper {
	title := chattransport.OneLine(child.Title, maxName)
	i := slices.IndexFunc(g.helpers, func(h *helper) bool { return h.child == child.ID })
	if i >= 0 {
		h := g.helpers[i]
		if title != "" && h.Name != title {
			h.Name = title
			g.reportHelpers()
		}
		return h
	}
	if len(g.helpers) >= maxHelpers {
		old := max(0, slices.IndexFunc(g.helpers, func(h *helper) bool { return h.State != chattransport.HelperRunning }))
		g.closeText(&g.helpers[old].voice)
		g.helpers = slices.Delete(g.helpers, old, old+1)
	}
	if title == "" {
		title = "helper"
	}
	h := &helper{child: child.ID, Helper: chattransport.Helper{Name: title, Kind: chattransport.HelperAgent}}
	h.voice = voice{helper: h, tools: map[string]*toolCall{}}
	g.helpers = append(g.helpers, h)
	g.reportHelpers()
	return h
}

func (g *generation) reportHelpers() {
	all := make([]chattransport.Helper, len(g.helpers))
	for i, h := range g.helpers {
		all[i] = h.Helper
	}
	g.note(false, func(k *known) { k.facts.Helpers = all })
}

var childStates = map[string]chattransport.HelperState{
	"created": chattransport.HelperRunning, "running": chattransport.HelperRunning, "completed": chattransport.HelperDone,
	"failed": chattransport.HelperFailed, "interrupted": chattransport.HelperFailed,
}

// childSaid reads the provider's own notification about a helper.
func (g *generation) childSaid(params json.RawMessage) {
	var in struct {
		Root   string          `json:"rootSessionId"`
		Child  string          `json:"childSessionId"`
		Title  string          `json:"title"`
		Type   string          `json:"type"`
		Update json.RawMessage `json:"update"`
		Status string          `json:"status"`
	}
	if json.Unmarshal(params, &in) != nil || !g.ready || in.Root != g.id || in.Child == "" || in.Child == g.id {
		return
	}
	switch in.Type {
	case "update":
		var kind struct {
			Kind string `json:"sessionUpdate"`
		}
		if json.Unmarshal(in.Update, &kind) == nil {
			g.converse(&g.helper(childSession{in.Child, in.Title}).voice, kind.Kind, in.Update)
		}
	case "status":
		h := g.helper(childSession{in.Child, in.Title})
		h.State = childStates[in.Status]
		if h.State != chattransport.HelperRunning {
			g.closeText(&h.voice)
			h.forgetTools()
		}
		g.reportHelpers()
	}
}

// madeBy looks whether a tool call names a helper. It can do so only after the
// helper has begun.
func (g *generation) madeBy(u toolUpdate, t *toolCall) {
	helpers := g.s.options.Helpers
	if helpers == nil || helpers.Made == nil {
		return
	}
	id := helpers.Made(t.tool, u.Input, u.Output)
	if id == "" || id == g.id {
		return
	}
	h := g.helper(childSession{ID: id})
	if h.Call == u.ID {
		return
	}
	h.Call = u.ID
	early := h.early
	h.early = nil
	for _, o := range early {
		o.Parent = h.Call
		g.s.emit(o)
	}
	g.reportHelpers()
}

// parent is the tool call this voice belongs to.
func (v *voice) parent() string {
	if v.helper == nil {
		return ""
	}
	return v.helper.Call
}

func (v *voice) maxToolBytes() int {
	if v.helper == nil {
		return maxToolBytes
	}
	return maxToolBytes / maxHelpers
}

// spoken puts on the stream what a voice says or does. The steps of a helper
// whose call is not known yet would look like those of the conversation, so
// they wait for it. Of a text only the whole waits, not its pieces.
func (g *generation) spoken(v *voice, turn chattransport.TurnID, e chattransport.Event) {
	h := v.helper
	if h == nil || h.Call != "" {
		g.observe(chattransport.Observation{Turn: turn, Parent: v.parent()}, e)
		return
	}
	if e.Kind == chattransport.EventTextDelta || e.Kind == chattransport.EventThinkingDelta || len(h.early) >= maxEarly {
		return
	}
	e.TurnID = string(turn)
	h.early = append(h.early, chattransport.Observation{Generation: g.number, Turn: turn, Call: e.ToolID, Event: &e})
}
