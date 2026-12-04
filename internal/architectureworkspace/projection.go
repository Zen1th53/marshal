// Package architectureworkspace projects accepted contracts and durable workspace records.
package architectureworkspace

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/architecturecodec"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

type Provenance struct {
	Task        string `json:"task,omitempty"`
	Reviewer    string `json:"reviewer,omitempty"`
	Session     string `json:"session,omitempty"`
	DraftDigest string `json:"draft_digest,omitempty"`
	Delivery    string `json:"delivery"`
	Commit      string `json:"commit,omitempty"`
	ObservedAt  string `json:"observed_at,omitempty"`
}

type Finding struct {
	Provenance       []Provenance `json:"provenance,omitempty"`
	EvidenceRevision int64        `json:"evidence_revision,omitempty"`
	EvidenceAt       string       `json:"evidence_at,omitempty"`
	Stale            bool         `json:"stale,omitempty"`
	StaleReason      string       `json:"stale_reason,omitempty"`
	ID               string       `json:"id"`
	Kind             string       `json:"kind"`
	Anchors          []string     `json:"anchors"`
	Created          string       `json:"created"`
	Updated          string       `json:"updated"`
	Title            string       `json:"title"`
	Severity         string       `json:"severity"`
	Evidence         string       `json:"evidence"`
	Source           string       `json:"source"`
	Status           string       `json:"status"`
	Part             string       `json:"part,omitempty"`
	Edge             string       `json:"edge,omitempty"`
	Area             string       `json:"area,omitempty"`
}
type Snapshot struct {
	Logic         *LogicView                          `json:"logic,omitempty"`
	Baseline      *Baseline                           `json:"baseline,omitempty"`
	Evidence      []EvidenceRef                       `json:"evidence_refs,omitempty"`
	Coverage      []Coverage                          `json:"coverage,omitempty"`
	History       []SetRef                            `json:"history,omitempty"`
	Selected      *SetRef                             `json:"selected,omitempty"`
	ReadOnly      bool                                `json:"read_only,omitempty"`
	StaleBaseline bool                                `json:"stale_baseline,omitempty"`
	Functions     map[string][]Capability             `json:"functions,omitempty"`
	Records       *Records                            `json:"records,omitempty"`
	Title         string                              `json:"title"`
	Notice        string                              `json:"notice"`
	Layouts       map[string]architecturecodec.Layout `json:"layouts"`
	Findings      map[string][]Finding                `json:"findings"`
	Members       map[string][]string                 `json:"members"`
	Areas         map[string][]Finding                `json:"areas"`
}

func Project(c projectcontext.Contract, observations []Finding) (Snapshot, error) {
	out := ProjectDiagram(c, observations)
	parents := map[string]string{}
	components := []any{}
	connections := []any{}
	for _, v := range c.Components {
		if v.Removed {
			continue
		}
		parents[v.ID] = v.Parent
		component := map[string]any{"id": v.ID, "name": v.ID, "responsibility": v.Responsibility, "technology": "", "files": v.Paths, "parent": v.Parent}
		if v.Parent == "" {
			delete(component, "parent")
		}
		components = append(components, component)
	}
	for _, e := range projectcontext.ContractConnections(c) {
		if _, ok := parents[e.From]; !ok {
			continue
		}
		if _, ok := parents[e.To]; !ok {
			continue
		}
		connection := map[string]any{"id": e.ID(), "source": e.From, "target": e.To, "label": e.Carries, "protocol": e.Protocol}
		if e.Access != "" {
			connection["access"] = e.Access
		}
		connections = append(connections, connection)
	}
	raw, err := json.Marshal(map[string]any{"title": c.ID, "purpose": c.Purpose, "components": components, "connections": connections, "constraints": []string{}})
	if err != nil {
		return out, err
	}
	out.Layouts, err = architecturecodec.GenericLayouts(raw)
	return out, err
}

// ProjectDiagram uses contract parents as areas and projects annotations and
// logic independently of the technical layout used by the caller.
func ProjectDiagram(c projectcontext.Contract, observations []Finding) Snapshot {
	out := Snapshot{Title: c.ID, Findings: map[string][]Finding{}, Areas: map[string][]Finding{}, Members: map[string][]string{}, Logic: projectLogic(c)}
	parents := map[string]string{}
	areaIDs := map[string]bool{}
	edges := map[string]projectcontext.Connection{}
	for _, part := range c.Components {
		if !part.Removed {
			parents[part.ID] = part.Parent
			if part.Parent != "" {
				areaIDs[part.Parent] = true
			}
		}
	}
	for _, edge := range projectcontext.ContractConnections(c) {
		_, from := parents[edge.From]
		_, to := parents[edge.To]
		if from && to {
			edges[edge.ID()] = edge
		}
	}
	for id, parent := range parents {
		out.Members[parent] = append(out.Members[parent], id)
	}
	for area := range out.Members {
		sort.Strings(out.Members[area])
	}
	owner := archconform.NewMap(c)
	seen := map[string]bool{}
	for _, f := range observations {
		if f.Severity == "" {
			f.Severity = "error"
		}
		if f.Status == "" {
			f.Status = "open"
		}
		file, _, _ := strings.Cut(f.Evidence, ":")
		target := owner.Owner(file)
		if target == "" {
			if _, ok := parents[f.Part]; ok {
				target = f.Part
			}
		}
		areas := map[string]bool{}
		if e, ok := edges[f.Edge]; ok {
			target = f.Edge
			for _, id := range []string{e.From, e.To} {
				rollup(parents, parents[id], areas)
			}
		} else if target != "" {
			if areaIDs[target] {
				rollup(parents, target, areas)
				target = ""
			} else {
				rollup(parents, parents[target], areas)
			}
		} else if areaIDs[f.Area] {
			rollup(parents, f.Area, areas)
		}
		if target == "" && len(areas) == 0 {
			areas[""] = true // The root area contains the entire accepted diagram.
		}

		keyBytes, _ := json.Marshal([]any{f.Title, f.Evidence, f.Source, f.Severity, f.Status, target, areas})
		key := string(keyBytes)
		if seen[key] {
			continue
		}
		seen[key] = true
		if target != "" {
			out.Findings[target] = append(out.Findings[target], f)
		}
		for area := range areas {
			out.Areas[area] = append(out.Areas[area], f)
		}
	}
	return out
}
func rollup(parents map[string]string, id string, seen map[string]bool) {
	for id != "" && !seen[id] {
		seen[id] = true
		id = parents[id]
	}
}
func Conformance(findings []archconform.Finding) []Finding {
	out := []Finding{}
	for _, f := range findings {
		out = append(out, Finding{Kind: f.Kind, Title: f.String(), Evidence: f.File, Part: f.Part, Source: "conformance", Severity: "error", Status: "open"})
	}
	return out
}

// Reviewer retains legacy file:part mismatch evidence without inferring topology.
func Reviewer(mismatches []string) []Finding {
	out := []Finding{}
	for _, text := range mismatches {
		fields := strings.SplitN(text, ":", 4)
		f := Finding{Kind: "mismatch", Title: text, Source: "reviewer", Severity: "warning", Status: "open"}
		if len(fields) > 1 {
			f.Evidence = strings.TrimSpace(fields[0])
			f.Part = strings.TrimSpace(fields[1])
			if line, err := strconv.Atoi(f.Part); err == nil && line > 0 {
				f.Evidence += ":" + f.Part
				f.Part = ""
				if len(fields) > 2 {
					f.Part = strings.TrimSpace(fields[2])
				}
			}
		}
		out = append(out, f)
	}
	return out
}
