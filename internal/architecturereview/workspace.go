package architecturereview

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/Zen1th53/marshal/internal/architecturecodec"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/redaction"
)

type workspaceView struct {
	Digest    string                                        `json:"digest,omitempty"`
	Revision  int64                                         `json:"revision,omitempty"`
	Logic     *architectureworkspace.LogicView              `json:"logic"`
	Findings  map[string][]workspaceFinding                 `json:"findings"`
	Areas     map[string][]workspaceFinding                 `json:"areas"`
	Functions map[string][]architectureworkspace.Capability `json:"functions,omitempty"`
	Notice    string                                        `json:"notice,omitempty"`
}

type workspaceFinding struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Evidence string `json:"evidence"`
	Source   string `json:"source"`
	Severity string `json:"severity"`
	Status   string `json:"status"`
	Stale    bool   `json:"stale,omitempty"`
}

func workspaceFindings(groups map[string][]architectureworkspace.Finding, redact func(string) string) map[string][]workspaceFinding {
	out := make(map[string][]workspaceFinding, len(groups))
	for key, findings := range groups {
		for _, f := range findings {
			out[key] = append(out[key], workspaceFinding{
				ID: f.ID, Title: redact(f.Title), Evidence: redact(f.Evidence),
				Source: redact(f.Source), Severity: redact(f.Severity), Status: redact(f.Status), Stale: f.Stale,
			})
		}
	}
	return out
}

func (r *Review) workspace(ctx context.Context, revision int64) (workspaceView, error) {
	view := workspaceView{Revision: revision}
	var raw json.RawMessage
	var layouts map[string]architecturecodec.Layout
	if revision == 0 {
		r.mu.Lock()
		var err error
		raw, err = json.Marshal(r.state["architecture"])
		view.Digest, _ = r.state["digest"].(string)
		layouts = r.layouts
		r.mu.Unlock()
		if err != nil {
			return view, err
		}
	} else {
		if r.config.History == nil {
			return view, errors.New("revision unavailable")
		}
		data, err := r.config.History(ctx, revision)
		if err != nil {
			return view, err
		}
		var archived struct {
			Architecture json.RawMessage `json:"architecture"`
		}
		if err := json.Unmarshal(data, &archived); err != nil {
			return view, err
		}
		raw = archived.Architecture
	}

	contract, edges, err := workspaceContract(raw)
	if err != nil {
		return view, err
	}
	var observations []architectureworkspace.Finding
	var records architectureworkspace.Records
	if revision == 0 && r.config.WorkspaceEvidence != nil {
		observations, records, view.Notice = r.config.WorkspaceEvidence(ctx, contract)
	}
	snapshot := architectureworkspace.ProjectDiagram(contract, observations)
	snapshot.Layouts = layouts
	mergeWorkspaceFindings(&snapshot, contract, observations, records, edges)
	var secrets []string
	if r.config.KnownSecrets != nil && (len(snapshot.Findings) > 0 || len(snapshot.Areas) > 0) {
		secrets = r.config.KnownSecrets()
	}
	redact := func(text string) string {
		return redaction.RedactContent(constitution.HideMarshalProtocol(text), secrets)
	}
	if revision == 0 && r.config.CodeRoot != "" {
		if err := architectureworkspace.LoadFunctions(r.config.CodeRoot, &snapshot); err != nil {
			view.Notice += " Function inventory unavailable."
		}
	}
	view.Logic, view.Functions = snapshot.Logic, snapshot.Functions
	view.Findings, view.Areas = workspaceFindings(snapshot.Findings, redact), workspaceFindings(snapshot.Areas, redact)
	return view, nil
}

// The drawing's stored IDs stay authoritative for comments and acceptance.
func workspaceContract(raw json.RawMessage) (projectcontext.Contract, map[string][]string, error) {
	var graph struct {
		Title, Purpose string
		Source         projectcontext.ContractRef `json:"source_contract"`
		Components     []struct {
			projectcontext.Component
			Files  []string
			Change projectcontext.Change
			Logic  []projectcontext.Lifecycle
		}
		Connections []struct {
			ID, Source, Target, Label string
			Change                    projectcontext.Change
		}
	}
	if err := json.Unmarshal(raw, &graph); err != nil {
		return projectcontext.Contract{}, nil, err
	}
	contract := projectcontext.Contract{ID: graph.Title, Purpose: graph.Purpose, Revision: graph.Source.Revision}
	if graph.Source.ID != "" {
		contract.ID = graph.Source.ID
	}
	for _, part := range graph.Components {
		part.Paths = part.Files
		part.Removed = part.Change == projectcontext.ChangeRemoved
		// Use the drawn edges, which distinguish removed and live dependencies.
		part.Dependencies = nil
		contract.Components = append(contract.Components, part.Component)
		if !part.Removed {
			contract.Logic = append(contract.Logic, part.Logic...)
		}
	}
	edges := map[string][]string{}
	for _, connection := range graph.Connections {
		if connection.Change == projectcontext.ChangeRemoved {
			continue
		}
		edge := projectcontext.Connection{From: connection.Source, To: connection.Target, Carries: connection.Label}
		edges[edge.ID()] = append(edges[edge.ID()], connection.ID)
		contract.Connections = append(contract.Connections, edge)
	}
	return contract, edges, nil
}

func mergeWorkspaceFindings(snapshot *architectureworkspace.Snapshot, contract projectcontext.Contract, observations []architectureworkspace.Finding, records architectureworkspace.Records, edges map[string][]string) {
	// Refresh the display copies without changing the retained findings or anchors.
	records.Findings = maps.Clone(records.Findings)
	for id, f := range records.Findings {
		f.Anchors = slices.Clone(f.Anchors)
		records.Findings[id] = f
	}
	records.RefreshFindings()

	identity := func(f architectureworkspace.Finding) [3]string {
		return [3]string{f.Title, f.Evidence, f.Source}
	}
	open := map[[3]string]bool{}
	for _, f := range observations {
		if f.Status == "" || f.Status == "open" {
			open[identity(f)] = true
		}
	}
	mergeFinding := func(dst map[string][]architectureworkspace.Finding, key string, f architectureworkspace.Finding) {
		for i, old := range dst[key] {
			if f.ID != "" && f.ID == old.ID || old.ID == "" && identity(f) == identity(old) {
				dst[key][i] = f
				return
			}
		}
		dst[key] = append(dst[key], f)
	}

	parents := map[string]string{}
	for parent, members := range snapshot.Members {
		for _, id := range members {
			parents[id] = parent
		}
	}
	endpoints := map[string]projectcontext.Connection{}
	for _, edge := range contract.Connections {
		endpoints[edge.ID()] = edge
	}
	for _, id := range slices.Sorted(maps.Keys(records.Findings)) {
		f := records.Findings[id]
		if (f.Status == "fixed" || f.Status == "verified") && open[identity(f)] {
			continue
		}
		areas := map[string]bool{"": true}
		rollup := func(area string) {
			for area != "" && !areas[area] {
				areas[area] = true
				area = parents[area]
			}
		}
		for _, anchor := range f.Anchors {
			element, ok := records.Elements[anchor]
			if !ok || element.Tombstone {
				continue
			}
			key := element.Key
			switch element.Kind {
			case "area":
				key = records.Areas[anchor].Key
				if _, ok := snapshot.Members[key]; ok {
					rollup(key)
				}
			case "block":
				if parent, ok := parents[key]; ok {
					mergeFinding(snapshot.Findings, key, f)
					rollup(parent)
				}
			case "edge":
				if edge, ok := endpoints[key]; ok {
					mergeFinding(snapshot.Findings, key, f)
					rollup(parents[edge.From])
					rollup(parents[edge.To])
				}
			}
		}
		for area := range areas {
			mergeFinding(snapshot.Areas, area, f)
		}
	}
	for key, ids := range edges {
		items := snapshot.Findings[key]
		if len(items) == 0 || len(ids) == 1 && ids[0] == key {
			continue
		}
		delete(snapshot.Findings, key)
		for _, id := range ids {
			for _, f := range items {
				mergeFinding(snapshot.Findings, id, f)
			}
		}
	}
}
