//go:build !governed

package app

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// structureRuntime is a project with source in three directories, one
// owner memory entry and no architecture.
func structureRuntime(t *testing.T) *Runtime {
	t.Helper()
	rt := browserContextRuntime(t)
	root := rt.ProjectRoot()
	writeRepoFile(t, root, "go.mod", "module example.com/shop\n\ngo 1.22\n")
	writeRepoFile(t, root, "main.go", "package main\n\nimport \"example.com/shop/store\"\n\nfunc main() { store.Open() }\n")
	writeRepoFile(t, root, "store/store.go", "package store\n\nimport \"example.com/shop/store/sql\"\n\nfunc Open() { sql.Dial() }\n")
	writeRepoFile(t, root, "store/sql/sql.go", "package sql\n\nfunc Dial() {}\n")
	gitTest(t, root, "add", "go.mod", "main.go", "store")
	gitTest(t, root, "commit", "-m", "shop")
	if err := rt.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: "MEM-structure-rule", ProjectID: rt.ProjectID(), Revision: 1, Kind: model.MemoryKindDecision, Lifecycle: model.MemoryDurable, Authority: model.AuthorityOperator,
		Confidence: model.ConfidenceVerified, Title: "One entry point", Body: "Keep the store behind one entry point.", Scope: "project", ScopeID: rt.ProjectID(),
		ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "runtime_service", Reference: "owner"}}
	rec.ContentDigest = rec.CanonicalDigest()
	if err := rt.store.WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rt
}

// The whole path with no model: Marshal drafts the structure from the code,
// it becomes the pending decision of the launch, the owner accepts it as it
// is, and it is the active architecture, which the code matches.
func TestStructureDraftBecomesTheArchitectureWithNoModel(t *testing.T) {
	rt := structureRuntime(t)
	ctx, s, project := t.Context(), rt.Store(), rt.ProjectContractBinding()
	queued := 0
	service := rt.MCPService(func(permission.Request) error { queued++; return nil })
	launch := MCPLaunch{ID: "launch-1", Owner: "owner", Provider: "claude", Session: "session"}

	draft, registered, err := service.RegisterStructureDraft(ctx, launch)
	if err != nil || !registered {
		t.Fatalf("register: %v %v", registered, err)
	}
	if draft.Parts != 3 || !archconform.StructureOnly(draft.Contract) || draft.Contract.Compiled == nil || draft.Status == archconform.Drifted || queued != 1 {
		t.Fatalf("draft = %+v, queued %d", draft, queued)
	}
	uses := contractUses(draft.Contract)
	if uses != "root -> store; store -> store-sql" {
		t.Fatalf("dependencies = %s", uses)
	}
	// The owner's memory is kept as context: the draft makes nothing binding.
	if len(draft.Contract.Required) != 1 || draft.Contract.Required[0].ID != "MEM-structure-rule" || draft.Contract.Required[0].Class != projectcontext.ContextOnly || draft.Contract.Required[0].Mandatory() {
		t.Fatalf("required = %+v", draft.Contract.Required)
	}
	pending, found, err := s.ReadPendingProjectContract(ctx, project, launch.ID)
	if err != nil || !found || pending.Digest != draft.Digest || pending.Revision != 1 {
		t.Fatalf("pending = %+v %v %v, want digest %s", pending, found, err, draft.Digest)
	}
	// One draft waits: opening the architecture again registers nothing.
	if _, again, err := service.RegisterStructureDraft(ctx, launch); err != nil || again || queued != 1 {
		t.Fatalf("second register: %v %v, queued %d", again, err, queued)
	}

	// The owner accepts the structure as it is.
	if _, _, err := s.RecordProjectContractInstruction(ctx, project, "session", launch.ID, "browser:structure-accept", store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if applied, err := rt.ApplyOwnerAcceptedProjectContract(ctx); err != nil || !applied {
		t.Fatalf("the accepted structure was not applied: %v %v", applied, err)
	}
	accepted, err := s.ReadAcceptedProjectContract(ctx, project)
	if err != nil || accepted.Digest != draft.Digest {
		t.Fatalf("accepted = %+v %v", accepted, err)
	}
	report, err := rt.ArchitectureCheck(ctx, "HEAD")
	if err != nil || report.Status == archconform.Drifted || len(report.Findings) != 0 || report.Legacy || report.Grouping == nil || report.Grouping.Parts != 3 {
		t.Fatalf("check = %+v %v", report, err)
	}
	// The Web status carries the three figures of the grouping.
	conformance, err := rt.ArchitectureConformance(ctx, "HEAD")
	drift := architectureDrift(conformance, err, architectureworkspace.Records{})
	if g := drift.Grouping; g == nil || g.Parts != 3 || g.LargestShare != 33 || g.CrossingShare != 100 || g.DirectoryUses != 2 || !g.StructureOnly {
		t.Fatalf("grouping = %+v (%v)", g, err)
	}
	// With an architecture accepted, Marshal drafts nothing more.
	if out, registered, err := service.RegisterStructureDraft(ctx, MCPLaunch{ID: "launch-2", Owner: "owner", Provider: "claude"}); err != nil || registered || out.Digest != "" {
		t.Fatalf("drafted over an accepted architecture: %+v %v %v", out, registered, err)
	}
	if out, err := rt.RegisterProjectStructureDraft(ctx); err != nil || out.Registered {
		t.Fatalf("registered over an accepted architecture: %+v %v", out, err)
	}
}

// With no Marshal chat the draft is still registered for the owner to see,
// once; printing it registers nothing.
func TestStructureDraftWithNoChat(t *testing.T) {
	rt := structureRuntime(t)
	ctx := t.Context()
	printed, err := rt.ProjectStructureDraft(ctx, "")
	if err != nil || printed.Registered || printed.Parts != 3 {
		t.Fatalf("printed = %+v %v", printed, err)
	}
	if _, found, err := rt.Store().ReadPendingProjectContract(ctx, rt.ProjectContractBinding(), ""); err != nil || found {
		t.Fatalf("printing registered a draft: %v %v", found, err)
	}
	out, err := rt.RegisterProjectStructureDraft(ctx)
	if err != nil || !out.Registered || out.Digest != printed.Digest {
		t.Fatalf("register = %+v %v, printed digest %s", out, err, printed.Digest)
	}
	pending, found, err := rt.Store().ReadPendingProjectContract(ctx, rt.ProjectContractBinding(), "")
	if err != nil || !found || pending.Digest != out.Digest || pending.Launch != StructureLaunch {
		t.Fatalf("pending = %+v %v %v", pending, found, err)
	}
	if again, err := rt.RegisterProjectStructureDraft(ctx); err != nil || again.Registered {
		t.Fatalf("second register = %+v %v", again, err)
	}

}
