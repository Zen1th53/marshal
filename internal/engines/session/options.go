package session

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/Zen1th53/marshal/internal/engines/session/wire"
)

// The options of a session that Marshal knows, by their category in the protocol.
const (
	Model  = "model"
	Effort = "thought_level"
	Mode   = "mode"
)

// Option is one setting of a session.
type Option struct {
	id, category, current string
	legacy                bool // from modes/models rather than configOptions
	choices               []Choice
}

// Choice is one value that can be chosen.
type Choice struct {
	ID, Name, About string
	No              bool // of a question: it refuses or skips
}

// adopt takes over the options in a reply or an update, which are always the
// whole set. It reports false when there are none.
func (s *Session) adopt(raw json.RawMessage) bool {
	before := s.optionLocked(Model).current
	defer func() {
		if s.optionLocked(Model).current != before {
			s.ran = "" // another one answers from now on
		}
	}()
	var in struct {
		Options []json.RawMessage `json:"configOptions"`
		Modes   *struct {
			Current   string `json:"currentModeId"`
			Available []struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				About string `json:"description"`
			} `json:"availableModes"`
		} `json:"modes"`
		Models *struct {
			Current   string `json:"currentModelId"`
			Available []struct {
				ID    string `json:"modelId"`
				Name  string `json:"name"`
				About string `json:"description"`
			} `json:"availableModels"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &in) != nil || (in.Options == nil && in.Modes == nil && in.Models == nil) {
		return false
	}
	type value struct {
		Value string `json:"value"`
		Name  string `json:"name"`
		About string `json:"description"`
	}
	var options []Option
	has := func(category string) bool {
		return slices.ContainsFunc(options, func(other Option) bool { return other.category == category })
	}
	for _, item := range in.Options {
		var o struct {
			ID       string            `json:"id"`
			Category string            `json:"category"`
			Current  any               `json:"currentValue"`
			Values   []json.RawMessage `json:"options"`
		}
		if json.Unmarshal(item, &o) != nil || o.ID == "" || !slices.Contains([]string{Model, Effort, Mode}, o.Category) || has(o.Category) {
			continue
		}
		found := Option{id: o.ID, category: o.Category}
		found.current, _ = o.Current.(string)
		for _, raw := range o.Values {
			var group struct {
				Values []value `json:"options"`
			}
			if json.Unmarshal(raw, &group) != nil {
				continue
			}
			if group.Values == nil {
				var one value
				_ = json.Unmarshal(raw, &one)
				group.Values = []value{one}
			}
			for _, v := range group.Values {
				if v.Value != "" {
					found.choices = append(found.choices, Choice{ID: v.Value, Name: first(plain(v.Name, 80), v.Value), About: plain(v.About, 200)})
				}
			}
		}
		options = append(options, found)
	}
	if in.Models != nil && !has(Model) && (in.Models.Current != "" || len(in.Models.Available) > 0) {
		found := Option{id: Model, category: Model, current: in.Models.Current, legacy: true}
		for _, m := range in.Models.Available {
			if m.ID != "" {
				found.choices = append(found.choices, Choice{ID: m.ID, Name: first(plain(m.Name, 80), m.ID), About: plain(m.About, 200)})
			}
		}
		options = append(options, found)
	}
	if in.Modes != nil && !has(Mode) && (in.Modes.Current != "" || len(in.Modes.Available) > 0) {
		found := Option{id: Mode, category: Mode, current: in.Modes.Current, legacy: true}
		for _, m := range in.Modes.Available {
			if m.ID != "" {
				found.choices = append(found.choices, Choice{ID: m.ID, Name: first(plain(m.Name, 80), m.ID), About: plain(m.About, 200)})
			}
		}
		options = append(options, found)
	}
	if in.Options != nil {
		for _, prev := range s.options {
			if prev.legacy && !has(prev.category) {
				options = append(options, prev)
			}
		}
		s.options = options
		return true
	}
	for _, found := range options {
		if i := slices.IndexFunc(s.options, func(o Option) bool { return o.category == found.category }); i >= 0 {
			s.options[i] = found
		} else {
			s.options = append(s.options, found)
		}
	}
	return len(options) > 0
}

func (s *Session) option(category string) Option {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.optionLocked(category)
}

func (s *Session) optionLocked(category string) Option {
	for _, o := range s.options {
		if o.category == category {
			return o
		}
	}
	return Option{}
}

// Current is what is set now.
func (s *Session) Current(category string) string { return s.option(category).current }

// Offered is what the engine lets the user choose.
func (s *Session) Offered(category string) []Choice { return slices.Clone(s.option(category).choices) }

func nameIn(list []Choice, id string) string {
	for _, c := range list {
		if c.ID == id {
			return c.Name
		}
	}
	return ""
}

// Choose sets an option. It fails unless the engine confirms the value; only for a
// mode it can take another one instead, which Modes then tells.
func (s *Session) Choose(ctx context.Context, category, value string) error {
	what := map[string]string{Model: "the model ", Effort: "the effort ", Mode: "the mode "}[category]
	refused := &Problem{Text: s.kind.title + " does not offer " + what + plain(value, 80) + " here."}
	o := s.option(category)
	if o.id == "" {
		return refused
	}
	method := "session/set_config_option"
	params := map[string]string{"sessionId": s.id, "configId": o.id, "value": value}
	if o.legacy {
		if len(o.choices) > 0 && !slices.ContainsFunc(o.choices, func(c Choice) bool { return c.ID == value }) {
			return refused
		}
		method = "session/set_" + category
		params = map[string]string{"sessionId": s.id, category + "Id": value}
		s.mu.Lock()
		s.heard = ""
		s.mu.Unlock()
	}
	done := ctx.Done()
	_, err := s.client.CallWhile(ctx, method, params, nil, func(raw json.RawMessage) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		select {
		case <-done:
			// The caller stopped waiting, so report the mode as an engine update.
			defer s.moved()
		default:
		}
		if o.legacy {
			// An empty acknowledgement confirms the selection unless the engine
			// explicitly reported what it used instead.
			s.adopt(raw)
			if category == Mode && s.heard != "" {
				value = s.heard
			}
			for i := range s.options {
				if s.options[i].category == category {
					s.options[i].current = value
				}
			}
			return nil
		}
		if !s.adopt(raw) {
			return refused
		}
		current := s.optionLocked(category).current
		if current == "" || category != Mode && current != value {
			return refused
		}
		return nil
	})
	var no *wire.Error
	if errors.As(err, &no) && no.Code != wire.NotSignedIn {
		return s.unwilling(o, value, no, refused)
	}
	return err
}

// unwilling is why an engine did not set an option. About a mode that it offers it
// can have a reason of its own.
func (s *Session) unwilling(o Option, value string, no *wire.Error, refused *Problem) *Problem {
	if o.category == Mode && nameIn(o.choices, value) != "" {
		return &Problem{Text: s.refusal(no).text}
	}
	return refused
}
