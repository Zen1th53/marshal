package marshal

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settings"
)

// A new conversation starts with the model that the user chose last in this project, in either
// window. Workers, plans and maps do not follow it: they begin as Settings say.

const leadKind, leadKey = "choice", "lead"

type lastLead struct {
	Engine, Model, Effort string
	Start                 settings.Start // what the settings said then; a changed one is newer
}

// lead is what both windows offer for a new conversation: the last choice as long as it still
// can be had, else what the settings say.
func (r *root) lead() settings.Start {
	start := r.start()
	kept, found, err := r.opened.Get(leadKind, leadKey)
	var last lastLead
	if err != nil || !found || json.Unmarshal(kept.Bytes, &last) != nil || last.Start != start || !r.has(last.Engine, last.Model) {
		return start
	}
	return settings.Start{Engine: last.Engine, Model: last.Model, Effort: last.Effort}
}

// has is false for a model that cannot be had now. While an engine has not told its models, the
// one that it had is taken for there.
func (r *root) has(engine, model string) bool {
	return slices.ContainsFunc(r.usable(), func(e engines.Engine) bool {
		known := r.engines.Known(engine, r.accounts()[engine])
		return e.Name == engine && e.Found && (!known.Read || slices.ContainsFunc(known.List, func(m engines.Model) bool { return m.ID == model }))
	})
}

// leadChosen keeps the model that a window named for the next message of a conversation, "" for
// a new one. Only another one than it had is a choice: a window names it with every message.
func (r *root) leadChosen(id string, v conversation.Voice) {
	had := r.lead()
	if id != "" {
		now, known := r.goesOn(id)
		if !known {
			return
		}
		had = settings.Start{Engine: now.Engine, Model: now.Model}
	}
	had.Engine = cmp.Or(had.Engine, r.leading())
	v.Engine = cmp.Or(v.Engine, had.Engine)
	had.Model = cmp.Or(had.Model, r.engines.Known(had.Engine, r.accounts()[had.Engine]).Usual)
	if v.Model == "" || v.Engine == had.Engine && v.Model == had.Model {
		return
	}
	data, err := json.Marshal(lastLead{v.Engine, v.Model, v.Effort, r.start()})
	if err == nil {
		err = r.opened.Put(project.Record{Kind: leadKind, Key: leadKey, Bytes: data})
	}
	if err != nil {
		r.note("conversation", "The model that was chosen last could not be saved.")
	} else if id != "" {
		r.next.moved.Store(true)
	}
}

func leadOf(m conversation.Message) conversation.Voice {
	return conversation.Voice{Engine: m.Engine, Model: m.Model, Effort: m.Effort}
}
