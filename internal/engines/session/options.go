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
	choices               []Choice
}

// Choice is one value that can be chosen.
type Choice struct{ ID, Name, About string }

// adopt takes over the options in a reply or an update, which are always the
// whole set. It reports false when there are none.
func (s *Session) adopt(raw json.RawMessage) bool {
	var in struct {
		Options []json.RawMessage `json:"configOptions"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Options == nil {
		return false
	}
	type value struct {
		Value string `json:"value"`
		Name  string `json:"name"`
		About string `json:"description"`
	}
	var options []Option
	for _, item := range in.Options {
		var o struct {
			ID       string            `json:"id"`
			Category string            `json:"category"`
			Current  any               `json:"currentValue"`
			Values   []json.RawMessage `json:"options"`
		}
		if json.Unmarshal(item, &o) != nil || o.ID == "" || !slices.Contains([]string{Model, Effort, Mode}, o.Category) ||
			slices.ContainsFunc(options, func(other Option) bool { return other.category == o.Category }) {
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
		if o.Category == Mode {
			s.mode = found.current
		}
		options = append(options, found)
	}
	s.options = options
	return true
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

// Choose sets an option. It fails unless the engine confirms the value.
func (s *Session) Choose(ctx context.Context, category, value string) error {
	what := map[string]string{Model: "the model ", Effort: "the effort ", Mode: "the mode "}[category]
	refused := &Problem{Text: s.kind.title + " does not offer " + what + plain(value, 80) + " here."}
	o := s.option(category)
	if o.id == "" {
		return refused
	}
	raw, err := s.client.Call(ctx, "session/set_config_option", map[string]string{"sessionId": s.id, "configId": o.id, "value": value})
	var no *wire.Error
	switch {
	case errors.As(err, &no) && no.Code != wire.NotSignedIn:
		return refused
	case err != nil:
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.adopt(raw) || s.optionLocked(category).current != value {
		return refused
	}
	return nil
}
