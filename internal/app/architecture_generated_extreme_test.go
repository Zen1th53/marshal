//go:build !governed

package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// The whole path of a generated revision with no model: the code changes
// under an accepted architecture, Marshal writes the next revision, a new
// use waits for the owner's decision, the owner allows it and accepts the
// revision, and the code matches the architecture again.
func TestGeneratedRevisionBecomesTheArchitectureWithNoModel(t *testing.T) {
	rt := structureRuntime(t)
	ctx, s, project, root := t.Context(), rt.Store(), rt.ProjectContractBinding(), rt.ProjectRoot()
	if _, err := rt.ProjectGeneratedRevision(ctx, "", nil); !errors.Is(err, ErrNoAcceptedArchitecture) {
		t.Fatalf("revision with nothing accepted: %v", err)
	}
	service := rt.MCPService(func(permission.Request) error { return nil })
	launch := MCPLaunch{ID: "launch-1", Owner: "owner", Provider: "claude", Session: "session"}
	if _, registered, err := service.RegisterStructureDraft(ctx, launch); err != nil || !registered {
		t.Fatalf("register the structure: %v %v", registered, err)
	}
	accept := func(ref string) {
		t.Helper()
		if _, _, err := s.RecordProjectContractInstruction(ctx, project, "session", launch.ID, "browser:"+ref, store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if applied, err := rt.ApplyOwnerAcceptedProjectContract(ctx); err != nil || !applied {
			t.Fatalf("%s was not applied: %v %v", ref, applied, err)
		}
	}
	accept("structure")
	first, err := s.ReadAcceptedProjectContract(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := rt.ProjectGeneratedRevision(ctx, "", nil); err != nil || out.Changed || len(out.NewUses) != 0 {
		t.Fatalf("revision of an unchanged project: %+v %v", out, err)
	}

	// The store stops using its SQL folder, the entry point starts using
	// it, and a new folder appears.
	writeRepoFile(t, root, "store/store.go", "package store\n\nfunc Open() {}\n")
	writeRepoFile(t, root, "main.go", "package main\n\nimport (\n\t\"example.com/shop/store\"\n\t\"example.com/shop/store/sql\"\n)\n\nfunc main() { store.Open(); sql.Dial() }\n")
	writeRepoFile(t, root, "jobs/run.go", "package jobs\n")
	gitTest(t, root, "add", "-A", "store", "main.go", "jobs")
	gitTest(t, root, "commit", "-qm", "rewire")

	out, err := rt.ProjectGeneratedRevision(ctx, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.NewUses) != 1 || out.NewUses[0].String() != "root -> store-sql" || len(out.NewUses[0].Sites) != 1 || out.NewUses[0].Sites[0].File != "main.go" {
		t.Fatalf("new uses = %+v", out.NewUses)
	}
	if len(out.Dropped) != 1 || out.Dropped[0].String() != "store -> store-sql" || len(out.Proposed) != 1 || out.Proposed[0].Path != "jobs" || out.Contract.Revision != 2 {
		t.Fatalf("revision = %+v", out)
	}
	// Marshal does not decide the new use: nothing is registered with it open.
	if held, registered, err := service.RegisterGeneratedRevision(ctx, launch, nil); err != nil || registered || held.Registered {
		t.Fatalf("registered with a new use undecided: %+v %v", held, err)
	}
	allow := []archconform.Pair{{From: "root", To: "store-sql"}}
	revision, registered, err := service.RegisterGeneratedRevision(ctx, launch, allow)
	if err != nil || !registered || !revision.Registered || len(revision.NewUses) != 0 || len(revision.Problems) != 0 {
		t.Fatalf("register the revision: %+v %v %v", revision, registered, err)
	}
	if revision.Contract.SupersedesDigest != first.Digest || !strings.HasPrefix(revision.Contract.RevisionReason, "Marshal wrote this revision from the code: ") {
		t.Fatalf("header = %q %q", revision.Contract.SupersedesDigest, revision.Contract.RevisionReason)
	}
	// The owner's memory keeps the class it was accepted with.
	if len(revision.Contract.Required) != 1 || revision.Contract.Required[0].Class != projectcontext.ContextOnly || revision.NewMemory != 0 {
		t.Fatalf("required = %+v", revision.Contract.Required)
	}
	pending, found, err := s.ReadPendingProjectContract(ctx, project, launch.ID)
	if err != nil || !found || pending.Digest != revision.Digest || pending.Revision != 2 {
		t.Fatalf("pending = %+v %v %v", pending, found, err)
	}
	accept("revision")
	accepted, err := s.ReadAcceptedProjectContract(ctx, project)
	if err != nil || accepted.Digest != revision.Digest || accepted.Version != 2 {
		t.Fatalf("accepted = %+v %v", accepted, err)
	}
	report, err := rt.ArchitectureCheck(ctx, "HEAD")
	if err != nil || len(report.Findings) != 0 || len(report.Sync) != 0 || report.Status == archconform.Drifted {
		t.Fatalf("check after the revision: %s %v %v %v", report.Status, report.Findings, report.Sync, err)
	}
	if again, err := rt.ProjectGeneratedRevision(ctx, "", nil); err != nil || again.Changed {
		t.Fatalf("a second revision still changes: %+v %v", again, err)
	}
}

// With no Marshal chat the revision is registered for the owner to see,
// once; printing it registers nothing.
func TestGeneratedRevisionWithNoChat(t *testing.T) {
	rt, dir, draft := compileFixture(t)
	ctx := t.Context()
	compiled, _ := compileDraft(t, rt, draft)
	acceptWatchContract(t, rt, compiled, "generated")
	if err := rt.store.InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, dir, "internal/api/h.go", "package api\n\nvar Y = 1\n")
	gitTest(t, dir, "commit", "-qam", "api no longer uses the store")
	printed, err := rt.ProjectGeneratedRevision(ctx, "", nil)
	if err != nil || !printed.Changed || printed.Registered || len(printed.Dropped) != 1 || printed.Dropped[0].String() != "api -> store" {
		t.Fatalf("printed = %+v %v", printed, err)
	}
	if _, found, err := rt.store.ReadPendingProjectContract(ctx, rt.ProjectContractBinding(), ""); err != nil || found {
		t.Fatalf("printing registered a revision: %v %v", found, err)
	}
	registered, err := rt.RegisterProjectGeneratedRevision(ctx, nil)
	if err != nil || !registered.Registered || registered.Digest != printed.Digest {
		t.Fatalf("registered = %+v %v", registered, err)
	}
	if again, err := rt.RegisterProjectGeneratedRevision(ctx, nil); err != nil || again.Registered {
		t.Fatalf("registered twice: %+v %v", again, err)
	}
}

// A legacy architecture is adopted by the same function: the revision
// keeps its parts and texts, is held to the exact rules, and once accepted
// the check is the exact one.
func TestGeneratedRevisionAdoptsALegacyArchitecture(t *testing.T) {
	rt, dir := conformanceRuntime(t, true)
	ctx := t.Context()
	before, err := rt.ArchitectureCheck(ctx, "HEAD")
	if err != nil || !before.Legacy {
		t.Fatalf("the fixture's architecture is legacy: %+v %v", before.Legacy, err)
	}
	if err := rt.store.InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	out, err := rt.RegisterProjectGeneratedRevision(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Adopted || !out.Changed || !out.Registered || len(out.NewUses) != 0 || len(out.Problems) != 0 || out.Contract.Compiled == nil {
		t.Fatalf("adoption = %+v", out)
	}
	accepted, err := rt.store.ReadAcceptedProjectContract(ctx, rt.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range accepted.Contract.Components {
		kept := contractPart(&out.Contract, v.ID)
		if kept == nil || kept.Responsibility != v.Responsibility {
			t.Fatalf("part %s lost its text: %+v", v.ID, kept)
		}
	}
	acceptWatchContract(t, rt, out.Contract, "adopted")
	after, err := rt.ArchitectureCheck(ctx, "HEAD")
	if err != nil || after.Legacy || after.Status == archconform.Drifted || len(after.Findings) != 0 {
		t.Fatalf("after adoption: legacy %v, %s, %v, %v (tree %s)", after.Legacy, after.Status, after.Findings, err, dir)
	}
}
