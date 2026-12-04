package architectureworkspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Baseline identifies local source and build inputs. Evidence remains local.
type Baseline struct {
	Commit      string   `json:"commit"`
	DirtyDigest string   `json:"dirty_digest"`
	BuildTags   []string `json:"build_tags"`
}
type SetRef struct {
	Kind     string `json:"kind"`
	Revision int64  `json:"revision"`
	Digest   string `json:"digest"`
}
type Connection struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	To       string `json:"to"`
	Label    string `json:"label"`
	Protocol string `json:"protocol,omitempty"`
	Access   string `json:"access,omitempty"`
}
type EvidenceRef struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
	Source string `json:"source"`
}
type Coverage struct {
	Scope    string   `json:"scope"`
	Status   string   `json:"status"`
	Evidence []string `json:"evidence"`
}

// ArchitectureSet is an immutable local snapshot, separate from contract authority.
// ContractBytes preserves the accepted canonical representation without upgrades.
type ArchitectureSet struct {
	Version        int               `json:"version"`
	Kind           string            `json:"kind"`
	Revision       int64             `json:"revision"`
	Parent         *SetRef           `json:"parent,omitempty"`
	Now            *SetRef           `json:"now,omitempty"`
	Baseline       Baseline          `json:"baseline"`
	ContractBytes  json.RawMessage   `json:"contract_bytes,omitempty"`
	ContractDigest string            `json:"contract_digest,omitempty"`
	Parents        map[string]string `json:"parents,omitempty"`
	Connections    []Connection      `json:"connections"`
	Records        Records           `json:"records"`
	Coverage       []Coverage        `json:"coverage"`
	Evidence       []EvidenceRef     `json:"evidence"`
	View           Snapshot          `json:"view"`
	Digest         string            `json:"digest"`
}

func (s ArchitectureSet) Ref() SetRef { return SetRef{s.Kind, s.Revision, s.Digest} }
func (s ArchitectureSet) Canonical() ([]byte, error) {
	s.Digest = ""
	return json.Marshal(s)
}
func (s *ArchitectureSet) Seal() error {
	if err := s.Validate(); err != nil {
		return err
	}
	raw, err := s.Canonical()
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	s.Digest = hex.EncodeToString(sum[:])
	return nil
}
func (s ArchitectureSet) Validate() error {
	if s.Version != 1 || (s.Kind != "NOW" && s.Kind != "THEN") || s.Revision < 1 {
		return fmt.Errorf("invalid set identity")
	}
	if (s.Revision == 1) != (s.Parent == nil) {
		return fmt.Errorf("invalid parent")
	}
	if s.Parent != nil && (s.Parent.Kind != s.Kind || s.Parent.Revision != s.Revision-1 || s.Parent.Digest == "") {
		return fmt.Errorf("invalid parent reference")
	}
	if s.Kind == "THEN" && (s.Now == nil || s.Now.Kind != "NOW" || s.Now.Revision < 1 || s.Now.Digest == "") {
		return fmt.Errorf("THEN requires exact NOW baseline")
	}
	if len(s.ContractBytes) > 0 {
		var c projectcontext.Contract
		if err := json.Unmarshal(s.ContractBytes, &c); err != nil {
			return err
		}
		digest, err := c.CanonicalDigest()
		if err != nil {
			return err
		}
		if digest != s.ContractDigest {
			return fmt.Errorf("contract digest mismatch")
		}
	} else if s.ContractDigest != "" {
		return fmt.Errorf("missing contract bytes")
	}
	aliases := map[string]string{}
	for id, e := range s.Records.Elements {
		if id == "" || id != e.ID {
			return fmt.Errorf("invalid element identity")
		}
		for _, a := range append([]string{e.Key}, e.Aliases...) {
			if old, ok := aliases[a]; ok && old != id {
				return fmt.Errorf("ambiguous alias")
			}
			aliases[a] = id
		}
	}
	for id, parent := range s.Parents {
		for _, ref := range []string{id, parent} {
			if err := s.Records.ValidateAnchor(ref); err != nil {
				return err
			}
			if s.Records.Elements[ref].Kind != "block" {
				return fmt.Errorf("invalid graph parent")
			}
		}
		visited := map[string]bool{id: true}
		for p := parent; p != ""; p = s.Parents[p] {
			if visited[p] {
				return fmt.Errorf("cyclic graph parent")
			}
			visited[p] = true
		}
	}
	seen := map[string]bool{}
	for _, e := range s.Connections {
		if seen[e.ID] || s.Records.Elements[e.ID].Kind != "edge" {
			return fmt.Errorf("invalid connection identity")
		}
		seen[e.ID] = true
		if err := s.Records.ValidateAnchor(e.ID); err != nil {
			return err
		}
		for _, id := range []string{e.From, e.To} {
			if err := s.Records.ValidateAnchor(id); err != nil {
				return err
			}
			if s.Records.Elements[id].Kind != "block" {
				return fmt.Errorf("invalid endpoint")
			}
		}
	}
	for id, a := range s.Records.Areas {
		if id != a.ID || s.Records.Elements[id].Kind != "area" {
			return fmt.Errorf("invalid area")
		}
		if !s.Records.Elements[id].Tombstone {
			if err := s.Records.ValidateMembers(a.Members); err != nil {
				return err
			}
		}
	}
	evidence := map[string]bool{}
	for _, e := range s.Evidence {
		if e.ID == "" || e.Digest == "" || evidence[e.ID] {
			return fmt.Errorf("invalid evidence")
		}
		evidence[e.ID] = true
	}
	for _, c := range s.Coverage {
		if c.Status != "unknown" && c.Status != "partial" && c.Status != "observed" {
			return fmt.Errorf("invalid coverage")
		}
		for _, id := range c.Evidence {
			if !evidence[id] {
				return fmt.Errorf("unknown evidence")
			}
		}
	}
	for _, f := range s.Records.Findings {
		for _, id := range f.Anchors {
			if _, ok := s.Records.Elements[id]; !ok {
				return fmt.Errorf("unknown finding anchor")
			}
		}
	}
	for _, n := range s.Records.Notes {
		if _, ok := s.Records.Elements[n.Anchor]; !ok {
			return fmt.Errorf("unknown note anchor")
		}
	}
	return nil
}
func NewLegacySet(c projectcontext.Contract, records Records, view Snapshot, baseline Baseline) (ArchitectureSet, error) {
	canonical, err := c.Canonical()
	if err != nil {
		return ArchitectureSet{}, err
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return ArchitectureSet{}, err
	}
	digest, err := c.CanonicalDigest()
	if err != nil {
		return ArchitectureSet{}, err
	}
	view.History = nil
	view.Selected = nil
	view.Records = nil
	view.ReadOnly = true
	s := ArchitectureSet{Version: 1, Kind: "NOW", Revision: 1, Baseline: baseline, ContractBytes: raw, ContractDigest: digest, Records: records, View: view, Coverage: []Coverage{{Scope: "project", Status: "unknown"}}}
	s.Parents = map[string]string{}
	for _, component := range c.Components {
		if component.Removed || component.Parent == "" {
			continue
		}
		child, ok := records.Resolve(component.ID)
		parent, ok2 := records.Resolve(component.Parent)
		if !ok || !ok2 {
			return s, fmt.Errorf("missing parent")
		}
		s.Parents[child.ID] = parent.ID
	}
	for _, e := range projectcontext.ContractConnections(c) {
		edge, ok := records.Resolve(e.ID())
		from, ok2 := records.Resolve(e.From)
		to, ok3 := records.Resolve(e.To)
		if ok && ok2 && ok3 && !edge.Tombstone {
			s.Connections = append(s.Connections, Connection{ID: edge.ID, From: from.ID, To: to.ID, Label: e.Carries, Protocol: e.Protocol, Access: e.Access})
		}
	}
	for _, f := range records.Findings {
		if f.Evidence != "" {
			sum := sha256.Sum256([]byte(f.Evidence))
			s.Evidence = append(s.Evidence, EvidenceRef{ID: f.ID, Digest: hex.EncodeToString(sum[:]), Source: f.Evidence})
		}
	}
	sort.Slice(s.Evidence, func(i, j int) bool { return s.Evidence[i].ID < s.Evidence[j].ID })
	return s, s.Seal()
}
func (s ArchitectureSet) Snapshot() Snapshot {
	v := s.Records.Overlay(s.View)
	v.Records = &s.Records
	v.Baseline = &s.Baseline
	v.Evidence = s.Evidence
	v.Coverage = s.Coverage
	ref := s.Ref()
	v.Selected = &ref
	v.ReadOnly = true
	return v
}
