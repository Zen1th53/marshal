package projectcontext

import (
	"fmt"
	"regexp"
	"sort"
)

// Lifecycle declares a sourced state machine or sequence owned by a component.
type Lifecycle struct {
	ID          string          `json:"id"`
	Component   string          `json:"component"`
	Source      string          `json:"source"`
	Steps       []LifecycleStep `json:"steps"`
	Transitions []LifecycleEdge `json:"transitions,omitempty"`
}

type LifecycleStep struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	Lane  string `json:"lane"`
	Order int    `json:"order"`
}

type LifecycleEdge struct {
	ID    string `json:"id"`
	From  string `json:"from"`
	To    string `json:"to"`
	Guard string `json:"guard,omitempty"`
}

var lifecycleID = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// CanonicalLifecycles validates and orders the lifecycle declarations.
func CanonicalLifecycles(logic []Lifecycle, activeComponents map[string]bool) ([]Lifecycle, error) {
	views := append([]Lifecycle(nil), logic...)
	seen := map[string]bool{}
	for i := range views {
		v := &views[i]
		if !lifecycleID.MatchString(v.ID) || seen[v.ID] || !activeComponents[v.Component] || !textOK(v.Source) || len(v.Steps) == 0 {
			return nil, fmt.Errorf("%w: lifecycle %q needs a unique ID, an active component, a source and steps", ErrInvalid, v.ID)
		}
		seen[v.ID] = true
		if err := v.canonicalize(); err != nil {
			return nil, err
		}
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })
	return views, nil
}

// LifecyclesByComponent groups declarations by their owning component ID.
func (c Contract) LifecyclesByComponent() map[string][]Lifecycle {
	byComponent := map[string][]Lifecycle{}
	for _, lifecycle := range c.Logic {
		byComponent[lifecycle.Component] = append(byComponent[lifecycle.Component], lifecycle)
	}
	return byComponent
}

func (v *Lifecycle) canonicalize() error {
	steps := map[string]bool{}
	for _, s := range v.Steps {
		if !lifecycleID.MatchString(s.ID) || steps[s.ID] || !textOK(s.Label) || !textOK(s.Lane) || s.Order < 0 || (s.Kind != "step" && s.Kind != "state") {
			return fmt.Errorf("%w: lifecycle %q has an invalid or duplicate step %q", ErrInvalid, v.ID, s.ID)
		}
		steps[s.ID] = true
	}
	edges := map[string]bool{}
	for _, e := range v.Transitions {
		if !lifecycleID.MatchString(e.ID) || edges[e.ID] || !steps[e.From] || !steps[e.To] || (e.Guard != "" && !textOK(e.Guard)) {
			return fmt.Errorf("%w: lifecycle %q has an invalid or duplicate transition %q", ErrInvalid, v.ID, e.ID)
		}
		edges[e.ID] = true
	}
	v.Steps = append([]LifecycleStep(nil), v.Steps...)
	v.Transitions = append([]LifecycleEdge(nil), v.Transitions...)
	sort.Slice(v.Steps, func(i, j int) bool { return v.Steps[i].ID < v.Steps[j].ID })
	sort.Slice(v.Transitions, func(i, j int) bool { return v.Transitions[i].ID < v.Transitions[j].ID })
	return nil
}
