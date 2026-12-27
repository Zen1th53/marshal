package choices

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
)

var start = own{
	first: write(Beginning{}),
	fits: func(data []byte) bool {
		var s *Beginning
		return json.Unmarshal(data, &s) == nil && s != nil && s.valid()
	},
	draw: func(data []byte, o Offered) ([]Part, string, string) {
		s, note := ReadStart(data), o.start.note
		if o.Off[s.Engine] {
			note = "The chosen engine is switched off, so Marshal decides."
		}
		return s.parts(o.start), s.words(), note
	},
	words: func(data []byte) string { return ReadStart(data).words() },
	pick: func(ctx context.Context, a Asked, option string) ([]byte, error) {
		s, err := a.on().Pick(ctx, option)
		return write(s), err
	},
}

// Beginning is what a new conversation starts with. "" leaves it to Marshal, or
// to the engine. The names are kept to be shown when an engine cannot be asked.
type Beginning struct {
	Engine     string `json:"engine"`
	EngineName string `json:"engineName"`
	Model      string `json:"model"`
	ModelName  string `json:"modelName"`
	Effort     string `json:"effort"`
	EffortName string `json:"effortName"`
}

func (s Beginning) valid() bool {
	return (s.Engine != "" || s.Model == "" && s.EngineName == "") &&
		(s.Model != "" || s.Effort == "" && s.ModelName == "") && (s.Effort != "" || s.EffortName == "")
}

// Named is an engine, a model or an effort.
type Named struct{ ID, Name string }

// Model is a model with the efforts it knows.
type Model struct {
	ID, Name string
	Efforts  []Named
}

// Offer is what can be chosen, for the engine of one Beginning.
type Offer struct {
	engine  string
	engines []Named
	models  []Model
	note    string // one plain sentence when something could not be asked
}

// Ask finds out what can be chosen when engineID is chosen. It may take long.
func (a Asked) Ask(ctx context.Context, engineID string) Offer {
	o := Offer{engine: engineID}
	if o.engines, o.note = a.listed(ctx); o.note != "" || engineID == "" {
		return o
	}
	if _, ok := name(o.engines, engineID); !ok {
		o.note = "The chosen engine is not available just now."
		return o
	}
	var err error
	if a.Models != nil {
		o.models, err = a.Models(ctx, engineID)
	}
	if a.Models == nil || err != nil {
		o.models = nil
		o.note = "The models could not be listed just now."
	}
	return o
}

// The id of an option holds the whole choice (engine, model, effort), so a click
// means the same whatever was changed in another window meanwhile.
func optionID(parts ...string) string {
	id := Start
	for _, p := range parts {
		id += "/" + url.PathEscape(p)
	}
	return id
}

// Pick turns the id of an option back into the choice, with its names. It asks
// for the models only when one was chosen.
func (a Asked) Pick(ctx context.Context, option string) (Beginning, error) {
	gone := refuse(notNow)
	path := strings.Split(option, "/")
	if path[0] != Start || len(path) > 4 {
		return Beginning{}, gone
	}
	path = path[1:]
	for i, p := range path {
		plain, err := url.PathUnescape(p)
		if err != nil || plain == "" {
			return Beginning{}, gone
		}
		path[i] = plain
	}
	var s Beginning
	if len(path) == 0 {
		return s, nil
	}
	askFor := ""
	if len(path) > 1 {
		askFor = path[0]
	}
	o := a.Ask(ctx, askFor)
	var ok bool
	s.Engine = path[0]
	if s.EngineName, ok = name(o.engines, s.Engine); !ok {
		return Beginning{}, gone
	}
	if len(path) == 1 {
		return s, nil
	}
	s.Model = path[1]
	m, ok := o.model(s.Model)
	if !ok {
		return Beginning{}, gone
	}
	s.ModelName = m.Name
	if len(path) == 3 {
		s.Effort = path[2]
		if s.EffortName, ok = name(m.Efforts, s.Effort); !ok {
			return Beginning{}, gone
		}
	}
	return s, nil
}

// parts are the engine, then the models of the chosen engine, then the efforts of
// the chosen model.
func (s Beginning) parts(o Offer) []Part {
	if o.engine != s.Engine {
		o.models = nil // the engine was changed while the models were asked for
	}
	engine := Part{Title: "Engine", Options: []Option{{optionID(), "Marshal decides", s.Engine == ""}}}
	engine.add(o.engines, Named{s.Engine, s.EngineName})
	if s.Engine == "" {
		return []Part{engine}
	}

	model := Part{Title: "Model", Options: []Option{{optionID(s.Engine), "The engine's usual one", s.Model == ""}}}
	var models []Named
	for _, m := range o.models {
		models = append(models, Named{m.ID, m.Name})
	}
	model.add(models, Named{s.Model, s.ModelName}, s.Engine)
	if s.Model == "" {
		return []Part{engine, model}
	}

	effort := Part{Title: "Effort", Options: []Option{{optionID(s.Engine, s.Model), "The model's usual one", s.Effort == ""}}}
	m, _ := o.model(s.Model)
	effort.add(m.Efforts, Named{s.Effort, s.EffortName}, s.Engine, s.Model)
	if len(effort.Options) == 1 {
		return []Part{engine, model}
	}
	return []Part{engine, model, effort}
}

// add appends what is offered, and the chosen one also when it is not offered.
func (p *Part) add(offered []Named, chosen Named, before ...string) {
	if _, ok := name(offered, chosen.ID); !ok && chosen.ID != "" {
		offered = append([]Named{chosen}, offered...)
	}
	for _, n := range offered {
		id := optionID(append(before[:len(before):len(before)], n.ID)...)
		p.Options = append(p.Options, Option{id, n.Name, n.ID == chosen.ID})
	}
}

func (s Beginning) words() string {
	if s.Engine == "" {
		return "Marshal decides"
	}
	words := s.EngineName
	for _, n := range []string{s.ModelName, s.EffortName} {
		if n != "" {
			words += " · " + n
		}
	}
	return words
}

// ReadStart returns a saved Beginning.
func ReadStart(data []byte) Beginning {
	var s Beginning
	_ = json.Unmarshal(data, &s) // Value returns only what fits
	return s
}

func (o Offer) model(id string) (Model, bool) {
	for _, m := range o.models {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

func name(among []Named, id string) (string, bool) {
	for _, n := range among {
		if n.ID == id {
			return n.Name, true
		}
	}
	return "", false
}

// Closest returns the start that is nearest to a choice of an earlier Marshal, to
// be saved: without the effort, or the model, that is gone. It is nil when the
// engine is gone. The error says that the engines could not be asked.
func (a Asked) Closest(ctx context.Context, engine, model, effort string) ([]byte, error) {
	if a.Engines == nil {
		return nil, refuse("The engines could not be listed just now.")
	}
	engines, err := a.Engines(ctx)
	if err != nil {
		return nil, &Problem{"The engines could not be listed just now.", err}
	}
	s := Beginning{Engine: engine}
	var ok bool
	if s.EngineName, ok = name(engines, engine); !ok {
		return nil, nil
	}
	if model == "" {
		return write(s), nil
	}
	if a.Models == nil {
		return nil, refuse("The models could not be listed just now.")
	}
	models, err := a.Models(ctx, engine)
	if err != nil {
		return nil, &Problem{"The models could not be listed just now.", err}
	}
	m, ok := Offer{models: models}.model(model)
	if !ok {
		return write(s), nil
	}
	s.Model, s.ModelName = m.ID, m.Name
	if s.EffortName, ok = name(m.Efforts, effort); ok {
		s.Effort = effort
	}
	return write(s), nil
}
