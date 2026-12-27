package choices

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
)

// Helpers is what workers use. Without an engine they use the conversation's.
type Helpers struct {
	Engine     string `json:"engine"`
	EngineName string `json:"engineName"`
	// Of is the model and effort that was chosen for each engine. It stays when
	// another engine is chosen.
	Of map[string]Beginning `json:"of"`
}

// workersUsual begins the id of the option that leaves the model to the engine.
const workersUsual = Workers + "-usual/"

var workers = own{
	first: write(Helpers{}),
	fits: func(data []byte) bool {
		var h *Helpers
		if json.Unmarshal(data, &h) != nil || h == nil || h.Engine == "" && h.EngineName != "" {
			return false
		}
		for engine, b := range h.Of {
			if engine != b.Engine || b.Model == "" || !b.valid() {
				return false
			}
		}
		return true
	},
	draw: func(data []byte, o Offered) ([]Part, string, string) {
		h, note := ReadWorkers(data), o.workers.note
		if o.Off[h.Engine] {
			note = "The chosen engine is switched off, so workers use the conversation's."
		}
		return h.parts(o.workers), h.words(), note
	},
	words: func(data []byte) string { return ReadWorkers(data).words() },
	pick: func(ctx context.Context, a Asked, option string) ([]byte, error) {
		// The ids are those of a new conversation's start under another name.
		engine, usual := strings.CutPrefix(option, workersUsual)
		rest, ours := strings.CutPrefix(option, Workers)
		if usual && strings.Contains(engine, "/") {
			return nil, refuse(notNow)
		}
		if usual {
			rest = "/" + engine
		}
		if !ours && !usual || rest != "" && rest[0] != '/' {
			return nil, refuse(notNow)
		}
		b, err := a.on().Pick(ctx, Start+rest)
		if err != nil {
			return nil, err
		}
		h := Helpers{Engine: b.Engine, EngineName: b.EngineName}
		if usual || b.Model != "" {
			h.Of = map[string]Beginning{b.Engine: b}
		}
		return write(h), nil
	},
	merge: func(saved, picked []byte) []byte {
		h, one := ReadWorkers(saved), ReadWorkers(picked)
		h.Engine, h.EngineName = one.Engine, one.EngineName
		if h.Of == nil {
			h.Of = map[string]Beginning{}
		}
		maps.Copy(h.Of, one.Of)
		maps.DeleteFunc(h.Of, func(_ string, b Beginning) bool { return b.Model == "" })
		if len(h.Of) == 0 {
			h.Of = nil // so that it is equal to the default again
		}
		return write(h)
	},
}

// ReadWorkers returns a saved choice for workers.
func ReadWorkers(data []byte) Helpers {
	var h Helpers
	_ = json.Unmarshal(data, &h) // only what fits is given
	return h
}

// now is what the workers of the chosen engine use.
func (h Helpers) now() Beginning {
	if b, ok := h.Of[h.Engine]; ok {
		return b
	}
	return Beginning{Engine: h.Engine, EngineName: h.EngineName}
}

func (h Helpers) parts(o Offer) []Part {
	parts := h.now().parts(o)
	for i := range parts {
		for j := range parts[i].Options {
			option := &parts[i].Options[j]
			rest := strings.TrimPrefix(option.ID, Start)
			option.ID = Workers + rest
			if i == 1 && j == 0 {
				option.ID = workersUsual + rest[1:]
			}
		}
	}
	parts[0].Options[0].Name = asConversation
	return parts
}

const asConversation = "The same as the conversation"

func (h Helpers) words() string {
	if h.Engine == "" {
		return asConversation
	}
	return h.now().words()
}
