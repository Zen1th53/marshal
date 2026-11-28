package architectureworkspace

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestSetLegacyRoundTripAndReferences(t *testing.T) {
	c := fixture()
	canonical, _ := c.Canonical()
	before, _ := json.Marshal(canonical)
	digest, _ := c.CanonicalDigest()
	var r Records
	r.Seed(c)
	v, err := Project(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewLegacySet(c, r, v, Baseline{Commit: "abc", DirtyDigest: "clean", BuildTags: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(s.ContractBytes, before) || s.ContractDigest != digest {
		t.Fatal("legacy bytes changed")
	}
	raw, _ := json.Marshal(s)
	var restored ArchitectureSet
	if err = json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if err = restored.Seal(); err != nil || restored.Digest != s.Digest {
		t.Fatalf("round trip: %v", err)
	}
	restored.Connections[0].From = "missing"
	if restored.Seal() == nil {
		t.Fatal("broken endpoint accepted")
	}
	restored = s
	restored.Coverage = []Coverage{{Scope: "project", Status: "observed", Evidence: []string{"missing"}}}
	if restored.Seal() == nil {
		t.Fatal("broken evidence accepted")
	}
}
func TestSetIdentityAcrossRevisions(t *testing.T) {
	c := fixture()
	var r Records
	r.Seed(c)
	old, _ := r.Resolve("api")
	edge, _ := r.Resolve(projectcontext.ContractConnections(c)[0].ID())
	if err := r.Rename(old.ID, "gateway"); err != nil {
		t.Fatal(err)
	}
	c.Components[1].ID = "gateway"
	c.Connections[0].From = "gateway"
	if err := r.Rename(edge.ID, projectcontext.ContractConnections(c)[0].ID()); err != nil {
		t.Fatal(err)
	}
	r.Seed(c)
	v, _ := Project(c, nil)
	s, err := NewLegacySet(c, r, v, Baseline{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Connections[0].ID != edge.ID {
		t.Fatal("edge identity lost")
	}
	raw, _ := json.Marshal(s)
	c.Components[1].Removed = true
	c.Connections = nil
	r.Seed(c)
	canonical, _ := c.Canonical()
	s.ContractBytes, _ = json.Marshal(canonical)
	s.ContractDigest, _ = c.CanonicalDigest()
	s.Records = r
	s.Connections = nil
	delete(s.Parents, old.ID)
	parent := SetRef{"NOW", 1, s.Digest}
	s.Parent = &parent
	s.Revision = 2
	// Area memberships from the new baseline exclude removed blocks.
	if err = s.Seal(); err != nil {
		t.Fatal(err)
	}
	if !s.Records.Elements[old.ID].Tombstone {
		t.Fatal("missing tombstone")
	}
	alias, ok := s.Records.Resolve("api")
	if !ok || alias.ID != old.ID {
		t.Fatal("alias lost")
	}
	var historical ArchitectureSet
	json.Unmarshal(raw, &historical)
	if historical.Records.Elements[old.ID].Tombstone {
		t.Fatal("historical mutation")
	}
}

func TestEmptySetAndParallelConnections(t *testing.T) {
	empty := ArchitectureSet{Version: 1, Kind: "NOW", Revision: 1, Coverage: []Coverage{{Scope: "project", Status: "unknown"}}}
	empty.Records.Init()
	if err := empty.Seal(); err != nil {
		t.Fatal(err)
	}
	c := fixture()
	var r Records
	r.Seed(c)
	view, _ := Project(c, nil)
	s, err := NewLegacySet(c, r, view, Baseline{})
	if err != nil {
		t.Fatal(err)
	}
	other := r.ensure("edge", "independent-channel")
	s.Records = r
	s.Connections = append(s.Connections, Connection{ID: other.ID, From: s.Connections[0].From, To: s.Connections[0].To, Label: "events"})
	if err = s.Seal(); err != nil {
		t.Fatal(err)
	}
	if s.Connections[0].ID == s.Connections[1].ID {
		t.Fatal("parallel connections collapsed")
	}
	s.Parents[s.Connections[0].From] = "missing"
	if s.Seal() == nil {
		t.Fatal("broken parent accepted")
	}
}

func TestThenPlannedDispositionUsesFrozenRecords(t *testing.T) {
	c := fixture()
	var r Records
	r.Seed(c)
	f, err := r.Observe(Finding{Title: "Proposed repair", Part: "api", Status: "planned", Source: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	r.Findings[f.ID] = f
	view, _ := Project(c, nil)
	view.Findings["api"] = []Finding{{ID: f.ID, Status: "verified"}}
	s, err := NewLegacySet(c, r, view, Baseline{})
	if err != nil {
		t.Fatal(err)
	}
	now := s.Ref()
	s.Kind = "THEN"
	s.Now = &now
	if err = s.Seal(); err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot().Findings["api"]; len(got) != 1 || got[0].Status != "planned" {
		t.Fatalf("target intent shown as verified: %v", got)
	}
}
