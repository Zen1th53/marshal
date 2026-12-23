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
	// Parts and Connections carry what a selected element's details panel
	// shows: purpose, files, parent, and the two ends of each connection.
	Parts       map[string]PartDetail       `json:"parts,omitempty"`
	Connections map[string]ConnectionDetail `json:"connections,omitempty"`
	// Drift is the live conformance badge of the current workspace. Saved
	// revisions never carry one.
	Drift *Drift `json:"drift,omitempty"`
}

// Drift states. A badge never claims more than the check proved: with no
// failure found it says PARTIAL, because imports are read from source text
// and not every rule is checked yet.
const (
	DriftDrifted = "DRIFTED"
	DriftPartial = "PARTIAL"
	DriftPending = "PENDING"
)

// Drift is how the code compares with the accepted architecture: the
// failures in the checked commit, and drift that Manual runs recorded and
// the owner has not closed yet.
type Drift struct {
	State          string `json:"state"`
	Commit         string `json:"commit,omitempty"`
	HeadFindings   int    `json:"head_findings"`
	ManualFindings int    `json:"manual_findings"`
	Reason         string `json:"reason"`
	// Grouping is shown beside the state, so a coarse grouping is seen
	// for what it is: a contract with one huge part checks little.
	Grouping *Grouping `json:"grouping,omitempty"`
	// Sync counts accepted statements the code no longer needs, such as a
	// dependency no import uses. They are out of date, not failures.
	Sync int `json:"sync,omitempty"`
	// Revision is set when a revision Marshal writes from the code would
	// settle something the check found.
	Revision *RevisionOffer `json:"revision,omitempty"`
}

// RevisionOffer is what a revision Marshal can write from the code, with no
// model, would settle, as the check of the commit shows it. The owner
// reviews and accepts that revision as any other; nothing here is forced.
type RevisionOffer struct {
	// Unused counts accepted dependencies no import uses any more,
	// Unowned source files no part owns, Emptied parts with no source file
	// left and Anchors cited places that are gone.
	Unused  int `json:"unused,omitempty"`
	Unowned int `json:"unowned,omitempty"`
	Emptied int `json:"emptied,omitempty"`
	Anchors int `json:"anchors,omitempty"`
	// NewUses counts uses of another part the accepted architecture does
	// not allow. Marshal does not decide them: the owner allows them in
	// the revision or returns the change to the worker.
	NewUses int `json:"new_uses,omitempty"`
	// Adoption is set for an architecture accepted before the exact
	// rules: the revision holds it to them.
	Adoption bool `json:"adoption,omitempty"`
}

// Grouping is three figures of the accepted architecture at the checked
// commit: how many parts own source, the share of the source files the
// largest part holds, and the share of the uses between directories that
// cross a part boundary. Shares are whole percentages.
type Grouping struct {
	Parts         int    `json:"parts"`
	LargestPart   string `json:"largest_part,omitempty"`
	LargestShare  int    `json:"largest_share"`
	CrossingShare int    `json:"crossing_share"`
	// DirectoryUses is how many uses between directories were counted; 0
	// means the crossing share says nothing.
	DirectoryUses int `json:"directory_uses"`
	// StructureOnly is set when no part is described yet.
	StructureOnly bool `json:"structure_only,omitempty"`
}

// PartDetail is one accepted component as the diagram details panel shows it.
type PartDetail struct {
	Kind    string   `json:"kind"`
	Purpose string   `json:"purpose,omitempty"`
	Files   []string `json:"files,omitempty"`
	Parent  string   `json:"parent,omitempty"`
	// Compiled marks a part of a compiled architecture: its dependencies
	// and its source-file count are Marshal's own, read from the code, and
	// its purpose is a model's or the owner's words. SourceFiles is that
	// count.
	Compiled    bool `json:"compiled,omitempty"`
	SourceFiles int  `json:"source_files,omitempty"`
	// Change is the last accepted revision that changed the part, or its
	// connections to the parts it uses. Nil when that is not known.
	Change *PartChange `json:"change,omitempty"`
}

// PartChange names an accepted architecture revision and the goal it was
// accepted for. Goal is empty when that was not recorded.
type PartChange struct {
	Revision int64  `json:"revision"`
	Goal     string `json:"goal,omitempty"`
}

// ConnectionDetail is one accepted connection as the diagram details panel shows it.
type ConnectionDetail struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Carries  string `json:"carries,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Access   string `json:"access,omitempty"`
	// Origin and Imports are a compiled architecture's: where the
	// connection comes from (extracted from the code, planned, or stated)
	// and the imported names Marshal read. Stated is true when Carries and
	// Protocol are a model's or the owner's words and not Marshal's.
	Origin  string `json:"origin,omitempty"`
	Imports string `json:"imports,omitempty"`
	Stated  bool   `json:"stated,omitempty"`
}

// connectionDetail is the details-panel view of one drawn connection. What
// Marshal extracted is kept apart from what a model stated, so the panel can
// label each.
func connectionDetail(edge projectcontext.ContractConnection) ConnectionDetail {
	d := ConnectionDetail{From: edge.From, To: edge.To, Carries: edge.Carries, Protocol: edge.Protocol, Access: edge.Access, Origin: edge.Origin, Imports: edge.Imports}
	if edge.Origin != "" && edge.Kind != projectcontext.ConnectionImport {
		d.Stated = edge.Carries != "" || edge.Protocol != ""
	}
	if edge.Origin == projectcontext.OriginExtracted && edge.Kind == projectcontext.ConnectionImport {
		// Marshal's own words are shown once, as the extracted line.
		d.Carries, d.Protocol = "", ""
	}
	return d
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

// RedactDetails passes the drawing's free text through redact before the
// snapshot leaves the process: part purposes and files, connection ends and
// carries, edge captions, and logic labels, sources and transition ends.
// Findings are redacted where they are produced. Map keys are element IDs the
// drawing needs and stay as they are.
func (s *Snapshot) RedactDetails(redact func(string) string) {
	if s == nil || redact == nil {
		return
	}
	for id, p := range s.Parts {
		files := make([]string, len(p.Files))
		for i, f := range p.Files {
			files[i] = redact(f)
		}
		p.Purpose, p.Files, p.Parent = redact(p.Purpose), files, redact(p.Parent)
		if p.Change != nil {
			p.Change = &PartChange{Revision: p.Change.Revision, Goal: redact(p.Change.Goal)}
		}
		s.Parts[id] = p
	}
	for id, c := range s.Connections {
		// Imported names come from the code and are redacted like any
		// other text; where a connection comes from is not text.
		c.From, c.To, c.Carries, c.Protocol, c.Imports = redact(c.From), redact(c.To), redact(c.Carries), redact(c.Protocol), redact(c.Imports)
		s.Connections[id] = c
	}
	s.Layouts = redactCaptions(s.Layouts, redact)
	if s.Logic != nil {
		for id, e := range s.Logic.Ends {
			s.Logic.Ends[id] = [2]string{redact(e[0]), redact(e[1])}
		}
		for id, text := range s.Logic.Labels {
			s.Logic.Labels[id] = redact(text)
		}
		for id, text := range s.Logic.Sources {
			s.Logic.Sources[id] = redact(text)
		}
		s.Logic.Source = redact(s.Logic.Source)
		s.Logic.Layouts = redactCaptions(s.Logic.Layouts, redact)
	}
}

// redactCaptions copies each layout's edges, so a shared layout is never changed.
func redactCaptions(layouts map[string]architecturecodec.Layout, redact func(string) string) map[string]architecturecodec.Layout {
	if layouts == nil {
		return nil
	}
	out := make(map[string]architecturecodec.Layout, len(layouts))
	for key, l := range layouts {
		edges := make([]architecturecodec.Edge, len(l.Edges))
		for i, e := range l.Edges {
			e.Caption = redact(e.Caption)
			edges[i] = e
		}
		if l.Edges == nil {
			edges = nil
		}
		l.Edges = edges
		out[key] = l
	}
	return out
}

// ProjectDiagram uses contract parents as areas and projects annotations and
// logic independently of the technical layout used by the caller.
func ProjectDiagram(c projectcontext.Contract, observations []Finding) Snapshot {
	out := Snapshot{Title: c.ID, Findings: map[string][]Finding{}, Areas: map[string][]Finding{}, Members: map[string][]string{}, Logic: projectLogic(c), Parts: map[string]PartDetail{}, Connections: map[string]ConnectionDetail{}}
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
			edges[edge.ID()] = edge.Connection
			out.Connections[edge.ID()] = connectionDetail(edge)
		}
	}
	for _, part := range c.Components {
		if part.Removed {
			continue
		}
		kind := "component"
		if areaIDs[part.ID] {
			kind = "area"
		}
		out.Parts[part.ID] = PartDetail{Kind: kind, Purpose: part.Responsibility, Files: part.Paths, Parent: part.Parent, Compiled: c.Compiled != nil, SourceFiles: part.SourceFiles}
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
