package architecturecodec

import (
	"fmt"
	"sort"
)

// LogicStep is an explicitly sourced step or state. Order is local to its lane.
type LogicStep struct {
	ID    string `json:"id"`
	Lane  string `json:"lane"`
	Order int    `json:"order"`
}
type LogicTransition struct {
	ID    string `json:"id"`
	From  string `json:"from"`
	To    string `json:"to"`
	Guard string `json:"guard"`
}

// LogicLayout reserves a separate return channel for every transition.
// Sorting copies keeps caller order and geometry independent of input order.
func LogicLayout(steps []LogicStep, transitions []LogicTransition) (Layout, error) {
	steps = append([]LogicStep(nil), steps...)
	transitions = append([]LogicTransition(nil), transitions...)
	sort.Slice(steps, func(i, j int) bool {
		a, b := steps[i], steps[j]
		if a.Lane != b.Lane {
			return a.Lane < b.Lane
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.ID < b.ID
	})
	sort.Slice(transitions, func(i, j int) bool { return transitions[i].ID < transitions[j].ID })
	out := Layout{Version: "logic-1", Width: 600, Height: 160, Nodes: []Node{}, Edges: []Edge{}}
	positions := map[string]Node{}
	lanes := map[string]int{}
	columns := map[string]int{}
	for _, s := range steps {
		if s.ID == "" {
			return out, fmt.Errorf("empty logic identity")
		}
		if _, ok := positions[s.ID]; ok {
			return out, fmt.Errorf("duplicate logic identity")
		}
		lane, ok := lanes[s.Lane]
		if !ok {
			lane = len(lanes)
			lanes[s.Lane] = lane
		}
		col := columns[s.Lane]
		columns[s.Lane]++
		n := Node{ID: s.ID, X: 40 + float64(col)*340, Y: 60 + float64(lane)*200, Width: 240, Height: 112}
		positions[s.ID] = n
		out.Nodes = append(out.Nodes, n)
		if n.X+n.Width+40 > out.Width {
			out.Width = n.X + n.Width + 40
		}
		if n.Y+160 > out.Height {
			out.Height = n.Y + 160
		}
	}
	totals := map[string]int{}
	for _, t := range transitions {
		totals[t.From]++
		totals[t.To]++
	}
	used := map[string]int{}
	port := func(n Node) float64 { used[n.ID]++; return n.X + n.Width*float64(used[n.ID])/float64(totals[n.ID]+1) }
	seen := map[string]bool{}
	for i, t := range transitions {
		a, ok := positions[t.From]
		b, ok2 := positions[t.To]
		if !ok || !ok2 || t.ID == "" || seen[t.ID] {
			return out, fmt.Errorf("invalid logic transition")
		}
		seen[t.ID] = true
		channel := out.Height + 40 + float64(i)*64
		ax, bx := port(a), port(b)
		points := [][2]float64{{ax, a.Y + a.Height}, {ax, channel}, {bx, channel}, {bx, b.Y + b.Height}}
		if a.ID == b.ID {
			points = [][2]float64{{a.X + a.Width, a.Y + 38}, {a.X + a.Width + 30, a.Y + 38}, {a.X + a.Width + 30, channel}, {ax, channel}, {ax, a.Y + a.Height}}
		}
		out.Edges = append(out.Edges, Edge{ID: t.ID, Points: points, LabelAt: [2]float64{(ax + bx) / 2, channel}, Caption: t.Guard})
	}
	out.Height += 80 + float64(len(transitions))*64
	return out, nil
}
