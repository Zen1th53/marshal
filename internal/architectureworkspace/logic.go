package architectureworkspace

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/architecturecodec"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// LogicView retains source and cross-links separately from contract authority.
type LogicView struct {
	Actors  map[string]string                   `json:"actors"`
	Layouts map[string]architecturecodec.Layout `json:"layouts"`
	Labels  map[string]string                   `json:"labels"`
	Kinds   map[string]string                   `json:"kinds"`
	Links   map[string][]string                 `json:"links"`
	Source  string                              `json:"source"`
	Sources map[string]string                   `json:"sources,omitempty"`
	// Ends names the from and to step of each transition, so a selected
	// step can light its transitions.
	Ends map[string][2]string `json:"ends,omitempty"`
}

func projectLogic(c projectcontext.Contract) *LogicView {
	v := &LogicView{Layouts: map[string]architecturecodec.Layout{}, Actors: map[string]string{}, Labels: map[string]string{}, Kinds: map[string]string{}, Links: map[string][]string{}, Ends: map[string][2]string{}, Source: "No known lifecycle source in this contract; behavior coverage unknown."}
	if len(c.Logic) != 0 {
		v.Source = "Lifecycle declarations from the project contract."
		v.Sources = map[string]string{}
		for _, lifecycle := range c.Logic {
			v.addLifecycle(lifecycle)
		}
		return v
	}
	owners := []string{}
	for _, p := range c.Components {
		if p.Removed {
			continue
		}
		for _, path := range p.Paths {
			if path == "internal/model/task.go" || strings.TrimSuffix(path, "/") == "internal/model" {
				owners = append(owners, p.ID)
				break
			}
		}
	}
	if len(owners) == 0 {
		return v
	}
	v.Source = "internal/model/task.go · ValidateTaskTransition · R0/R1 and R2/R3 · matching commit required for approvals; claim handled separately"
	statuses := []model.TaskStatus{model.TaskProposed, model.TaskReady, model.TaskClaimed, model.TaskWorking, model.TaskBlocked, model.TaskReview, model.TaskQA, model.TaskSecurityReview, model.TaskReadyToMerge, model.TaskMerged, model.TaskCancelled, model.TaskSuperseded}
	roles := []model.Role{model.RoleDeveloper, model.RoleReviewer, model.RoleQA, model.RoleAppSec, model.RoleArchitect, model.RoleAdmin, model.RoleOrchestrator}
	states := []architecturecodec.LogicStep{}
	steps := []architecturecodec.LogicStep{}
	edges := []architecturecodec.LogicTransition{}
	for i, s := range statuses {
		id := "task:state:" + string(s)
		states = append(states, architecturecodec.LogicStep{ID: id, Lane: "Task states", Order: i})
		v.Labels[id] = string(s)
		v.Kinds[id] = "state"
	}
	for _, role := range roles {
		for i, from := range statuses {
			for _, to := range statuses {
				low := model.ValidateTaskTransition(from, to, model.R0, role, "head", "head") == nil
				high := model.ValidateTaskTransition(from, to, model.R2, role, "head", "head") == nil
				if !low && !high {
					continue
				}
				id := "task:transition:" + string(role) + ":" + string(from) + ":" + string(to)
				guard := string(role)
				if low && !high {
					guard += " · R0/R1 only"
				}
				if model.ValidateTaskTransition(from, to, model.R0, role, "head", "stale") != nil && low {
					guard += " · matching commit"
				}
				label := string(from) + " → " + string(to)
				edges = append(edges, architecturecodec.LogicTransition{ID: id, From: "task:state:" + string(from), To: "task:state:" + string(to), Guard: guard})
				v.Ends[id] = [2]string{"task:state:" + string(from), "task:state:" + string(to)}
				steps = append(steps, architecturecodec.LogicStep{ID: id + ":step", Lane: string(role), Order: i})
				v.Labels[id] = guard
				v.Kinds[id] = "transition"
				v.Labels[id+":step"] = string(role) + ": " + label
				v.Kinds[id+":step"] = "lane step"
				v.Actors[id+":step"] = string(role)
			}
		}
	}
	lanes, _ := architecturecodec.LogicLayout(steps, nil)
	for _, role := range roles {
		selected := []architecturecodec.LogicTransition{}
		for _, edge := range edges {
			if strings.HasPrefix(edge.ID, "task:transition:"+string(role)+":") {
				selected = append(selected, edge)
			}
		}
		machine, _ := architecturecodec.LogicLayout(states, selected)
		v.Layouts["Task state machine · "+string(role)] = machine
	}
	v.Layouts["Task actor lanes"] = lanes
	for _, id := range owners {
		v.Links[id] = []string{"Task actor lanes", "Task state machine · developer"}
	}
	return v
}

func (v *LogicView) addLifecycle(lifecycle projectcontext.Lifecycle) {
	prefix := "logic:" + lifecycle.ID + ":"
	steps := make([]architecturecodec.LogicStep, 0, len(lifecycle.Steps))
	edges := make([]architecturecodec.LogicTransition, 0, len(lifecycle.Transitions))
	for _, s := range lifecycle.Steps {
		steps = append(steps, architecturecodec.LogicStep{ID: prefix + "step:" + s.ID, Lane: s.Lane, Order: s.Order})
	}
	for _, e := range lifecycle.Transitions {
		edges = append(edges, architecturecodec.LogicTransition{ID: prefix + "transition:" + e.ID, From: prefix + "step:" + e.From, To: prefix + "step:" + e.To, Guard: e.Guard})
	}
	layout, err := architecturecodec.LogicLayout(steps, edges)
	if err != nil {
		return
	}
	for i, s := range lifecycle.Steps {
		id := steps[i].ID
		v.Labels[id], v.Kinds[id], v.Actors[id] = s.Label, s.Kind, s.Lane
	}
	for _, e := range edges {
		label := v.Labels[e.From] + " → " + v.Labels[e.To]
		if e.Guard != "" {
			label += " · " + e.Guard
		}
		v.Labels[e.ID], v.Kinds[e.ID] = label, "transition"
		v.Ends[e.ID] = [2]string{e.From, e.To}
	}
	for i := range layout.Edges {
		if layout.Edges[i].Caption == "" {
			layout.Edges[i].Caption = v.Labels[layout.Edges[i].ID]
		}
	}
	v.Layouts[lifecycle.ID] = layout
	v.Sources[lifecycle.ID] = lifecycle.Source
	v.Links[lifecycle.Component] = append(v.Links[lifecycle.Component], lifecycle.ID)
}
