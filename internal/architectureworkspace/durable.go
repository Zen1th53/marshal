package architectureworkspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

type Element struct {
	ChangedRevision int64    `json:"changed_revision,omitempty"`
	ChangedAt       string   `json:"changed_at,omitempty"`
	Fingerprint     string   `json:"fingerprint,omitempty"`
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	Key             string   `json:"key"`
	Aliases         []string `json:"aliases"`
	Tombstone       bool     `json:"tombstone"`
}
type Member struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
type Area struct {
	ID      string   `json:"id"`
	Key     string   `json:"key"`
	Members []Member `json:"members"`
	Edited  bool     `json:"edited"`
}
type Note struct {
	ID      string `json:"id"`
	Anchor  string `json:"anchor"`
	Text    string `json:"text"`
	Created string `json:"created"`
}
type Records struct {
	Revision int64              `json:"revision"`
	Elements map[string]Element `json:"elements"`
	Areas    map[string]Area    `json:"areas"`
	Findings map[string]Finding `json:"findings"`
	Notes    map[string]Note    `json:"notes"`
}

func StableID(kind, key string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + key))
	return kind + "-" + hex.EncodeToString(sum[:16])
}
func (r *Records) Init() {
	if r.Elements == nil {
		r.Elements = map[string]Element{}
	}
	if r.Areas == nil {
		r.Areas = map[string]Area{}
	}
	if r.Findings == nil {
		r.Findings = map[string]Finding{}
	}
	if r.Notes == nil {
		r.Notes = map[string]Note{}
	}
}
func (r Records) Resolve(key string) (Element, bool) {
	for _, e := range r.Elements {
		if e.ID == key || e.Key == key {
			return e, true
		}
		for _, a := range e.Aliases {
			if a == key {
				return e, true
			}
		}
	}
	return Element{}, false
}
func (r *Records) ensure(kind, key string) Element {
	if e, ok := r.Resolve(key); ok && e.Kind == kind {
		e.Tombstone = false
		r.Elements[e.ID] = e
		return e
	}
	e := Element{ID: StableID(kind, key), Kind: kind, Key: key, Aliases: []string{key}}
	r.Elements[e.ID] = e
	return e
}

// Seed materializes declared hierarchy, edges and paths. Edited areas are retained.
// Contract bytes and contract identities are never changed.
func (r *Records) Seed(c projectcontext.Contract) {
	r.Init()
	before := map[string]Element{}
	for id, e := range r.Elements {
		before[id] = e
	}
	defer func() {
		for id, e := range r.Elements {
			var content any = []any{e.Kind, e.Key, e.Tombstone}
			if e.Kind == "block" {
				for _, c := range c.Components {
					if c.ID == e.Key {
						content = []any{e.Key, e.Tombstone, c}
						break
					}
				}
			}
			if e.Kind == "edge" {
				for _, edge := range projectcontext.ContractConnections(c) {
					if edge.ID() == e.Key {
						content = []any{e.Key, e.Tombstone, edge}
						break
					}
				}
			}
			if e.Kind == "area" {
				content = []any{e.Key, e.Tombstone, r.Areas[id].Members}
			}
			raw, _ := json.Marshal(content)
			e.Fingerprint = StableID("content", string(raw))
			old, ok := before[id]
			if !ok || old.Fingerprint != e.Fingerprint || old.Tombstone != e.Tombstone {
				e.ChangedRevision = r.Revision + 1
				e.ChangedAt = time.Now().UTC().Format(time.RFC3339Nano)
			}
			r.Elements[id] = e
		}
		r.RefreshFindings()
	}()
	for id, e := range r.Elements {
		if e.Kind == "area" && strings.HasPrefix(e.Key, "path:") {
			continue
		}
		e.Tombstone = true
		r.Elements[id] = e
	}
	logic := projectLogic(c)
	for key, kind := range logic.Kinds {
		r.ensure(kind, key)
	}
	members := map[string][]Member{"": {}}
	parents := map[string]string{}
	for _, p := range c.Components {
		if !p.Removed {
			parents[p.ID] = p.Parent
		}
	}
	for _, p := range c.Components {
		if p.Removed {
			continue
		}
		e := r.ensure("block", p.ID)
		members[""] = append(members[""], Member{"element", e.ID})
		seen := map[string]bool{}
		for parent := p.Parent; parent != "" && !seen[parent]; parent = parents[parent] {
			seen[parent] = true
			members[parent] = append(members[parent], Member{"element", e.ID})
		}
		for _, path := range p.Paths {
			seen := map[string]bool{}
			for parent := p.ID; parent != "" && !seen[parent]; parent = parents[parent] {
				seen[parent] = true
				members[parent] = append(members[parent], Member{"path", path})
			}
			members[""] = append(members[""], Member{"path", path})
		}
	}
	for _, edge := range projectcontext.ContractConnections(c) {
		from, ok := r.Resolve(edge.From)
		to, ok2 := r.Resolve(edge.To)
		if !ok || !ok2 || from.Tombstone || to.Tombstone {
			continue
		}
		e := r.ensure("edge", edge.ID())
		members[""] = append(members[""], Member{"element", e.ID})
		for key, list := range members {
			hasFrom, hasTo := false, false
			for _, m := range list {
				hasFrom = hasFrom || m.ID == from.ID
				hasTo = hasTo || m.ID == to.ID
			}
			if key != "" && hasFrom && hasTo {
				members[key] = append(members[key], Member{"element", e.ID})
			}
		}
	}
	for key, list := range members {
		unique := map[Member]bool{}
		compact := []Member{}
		for _, m := range list {
			if !unique[m] {
				unique[m] = true
				compact = append(compact, m)
			}
		}
		sort.Slice(compact, func(i, j int) bool {
			if compact[i].Kind != compact[j].Kind {
				return compact[i].Kind < compact[j].Kind
			}
			return compact[i].ID < compact[j].ID
		})
		list = compact
		// The root is a declared whole-contract scope, never a fallback bucket.
		e := r.ensure("area", "area:"+key)
		if old, ok := r.Areas[e.ID]; !ok || !old.Edited {
			r.Areas[e.ID] = Area{ID: e.ID, Key: key, Members: list}
		}
	}
}
func (r Records) ValidateAnchor(id string) error {
	e, ok := r.Elements[id]
	if !ok || e.Tombstone {
		return fmt.Errorf("unknown or removed anchor %q", id)
	}
	return nil
}
func (r Records) ValidateMembers(members []Member) error {
	seen := map[Member]bool{}
	for _, m := range members {
		if seen[m] {
			return fmt.Errorf("duplicate member")
		}
		seen[m] = true
		switch m.Kind {
		case "element", "step":
			if err := r.ValidateAnchor(m.ID); err != nil {
				return err
			}
			if r.Elements[m.ID].Kind == "area" {
				return fmt.Errorf("areas require concrete members")
			}
			if m.Kind == "step" && r.Elements[m.ID].Kind != "step" {
				return fmt.Errorf("member is not a step")
			}
		case "path", "package":
			if m.ID == "" || strings.HasPrefix(m.ID, "/") || strings.Contains(m.ID, "\\") {
				return fmt.Errorf("invalid path member")
			}
			for _, part := range strings.Split(m.ID, "/") {
				if part == ".." || part == "." || part == "" {
					return fmt.Errorf("invalid path member")
				}
			}
		default:
			return fmt.Errorf("invalid member kind")
		}
	}
	return nil
}
func (r *Records) Rename(id, key string) error {
	if err := r.ValidateAnchor(id); err != nil {
		return err
	}
	if _, ok := r.Resolve(key); ok || key == "" {
		return fmt.Errorf("alias already exists or empty")
	}
	e := r.Elements[id]
	e.Aliases = append(e.Aliases, e.Key)
	e.Key = key
	e.ChangedRevision = r.Revision + 1
	e.ChangedAt = time.Now().UTC().Format(time.RFC3339Nano)
	r.Elements[id] = e
	return nil
}
func (r Records) ValidateFinding(f Finding) error {
	if f.ID == "" || f.Kind == "" || f.Source == "" || len(f.Anchors) == 0 {
		return fmt.Errorf("finding identity, source and anchors required")
	}
	switch f.Status {
	case "open", "planned", "fixing", "fixed", "verified":
	default:
		return fmt.Errorf("invalid finding status")
	}
	switch f.Severity {
	case "error", "warning", "info":
	default:
		return fmt.Errorf("invalid finding severity")
	}
	if (f.Status == "fixed" || f.Status == "verified") && f.Evidence == "" {
		return fmt.Errorf("closure requires evidence")
	}
	for _, a := range f.Anchors {
		if err := r.ValidateAnchor(a); err != nil {
			if e, ok := r.Elements[a]; !ok || !e.Tombstone || !f.Stale {
				return err
			}
		}
	}
	return nil
}

// Observe resolves producer anchors before storage. Unknown files get a named,
// explicitly enumerated path scope; invalid explicit anchors are rejected.
func (r *Records) Observe(f Finding) (Finding, error) {
	if f.Status == "" {
		f.Status = "open"
	}
	if f.Severity == "" {
		f.Severity = "error"
	}
	if f.Kind == "" {
		f.Kind = "conformance"
	}
	if f.Source == "" {
		f.Source = "conformance"
	}
	key := f.Edge
	if key == "" {
		key = f.Part
	}
	if f.Area != "" {
		key = "area:" + f.Area
	}
	if len(f.Anchors) == 0 {
		if e, ok := r.Resolve(key); ok {
			f.Stale = e.Tombstone
			f.Anchors = []string{e.ID}
		} else {
			file, _, _ := strings.Cut(f.Evidence, ":")
			if file == "" {
				return f, fmt.Errorf("observation has no known anchor")
			}
			if err := r.ValidateMembers([]Member{{"path", file}}); err != nil {
				return f, err
			}
			e := r.ensure("area", "path:"+file)
			r.Areas[e.ID] = Area{ID: e.ID, Key: e.Key, Members: []Member{{"path", file}}, Edited: true}
			if e.Fingerprint == "" {
				raw, _ := json.Marshal([]any{e.Key, e.Tombstone, r.Areas[e.ID].Members})
				e.Fingerprint = StableID("content", string(raw))
				e.ChangedRevision = r.Revision + 1
				e.ChangedAt = time.Now().UTC().Format(time.RFC3339Nano)
				r.Elements[e.ID] = e
			}
			f.Area = e.Key
			f.Anchors = []string{e.ID}
		}
	}
	for i, anchor := range f.Anchors {
		if e, ok := r.Resolve(anchor); ok {
			f.Stale = f.Stale || e.Tombstone
			f.Anchors[i] = e.ID
		}
	}
	sort.Strings(f.Anchors)
	f.Anchors = compactAnchors(f.Anchors)
	f.Title = strings.TrimSpace(f.Title)
	if f.ID == "" {
		f.ID = StableID("finding", f.Source+"\x00"+f.Kind+"\x00"+f.Title+"\x00"+f.Evidence+"\x00"+strings.Join(f.Anchors, ","))
	}
	return f, r.ValidateFinding(f)
}

func (r Records) Overlay(s Snapshot) Snapshot {
	r.RefreshFindings()
	s.Records = &r
	s.Findings = map[string][]Finding{}
	s.Areas = map[string][]Finding{}
	s.Members = map[string][]string{}
	for id, a := range r.Areas {
		if r.Elements[id].Tombstone {
			continue
		}
		for _, m := range a.Members {
			label := m.Kind + ": " + m.ID
			if e, ok := r.Elements[m.ID]; ok {
				label = e.Kind + ": " + e.Key
			}
			s.Members[a.Key] = append(s.Members[a.Key], label)
		}
	}
	for _, f := range r.Findings {
		for _, anchor := range f.Anchors {
			e, exists := r.Elements[anchor]
			if !exists || e.Tombstone {
				s.Areas[""] = append(s.Areas[""], f)
				continue
			}
			if e.Kind == "area" {
				s.Areas[r.Areas[anchor].Key] = append(s.Areas[r.Areas[anchor].Key], f)
			} else {
				s.Findings[e.Key] = append(s.Findings[e.Key], f)
			}
			for _, a := range r.Areas {
				if r.Elements[a.ID].Tombstone {
					continue
				}
				for _, m := range a.Members {
					if m.ID == anchor && m.Kind == "element" {
						s.Areas[a.Key] = append(s.Areas[a.Key], f)
						break
					}
				}
			}
		}
	}
	for key := range s.Findings {
		sortFindings(s.Findings[key])
	}
	for key := range s.Areas {
		sortFindings(s.Areas[key])
	}
	return s
}
func sortFindings(f []Finding) { sort.Slice(f, func(i, j int) bool { return f[i].ID < f[j].ID }) }
