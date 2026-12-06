package main

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
)

func fixtureTree(t *testing.T, name string) (Fixture, archconform.Tree) {
	t.Helper()
	f, err := loadFixture(name)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := materialize(f, dir); err != nil {
		t.Fatal(err)
	}
	tree, err := commitTree(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return f, tree
}

func sortedSet(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range items {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// difference returns what is only in got and what is only in want.
func difference(got, want []string) (extra, missing []string) {
	g, w := map[string]bool{}, map[string]bool{}
	for _, s := range got {
		g[s] = true
	}
	for _, s := range want {
		w[s] = true
	}
	for s := range g {
		if !w[s] {
			extra = append(extra, s)
		}
	}
	for s := range w {
		if !g[s] {
			missing = append(missing, s)
		}
	}
	sort.Strings(extra)
	sort.Strings(missing)
	return extra, missing
}

func expectSame(t *testing.T, what string, got, want []string) {
	t.Helper()
	extra, missing := difference(sortedSet(got), sortedSet(want))
	if len(extra)+len(missing) > 0 {
		t.Errorf("%s: wrong (not in the truth) %v; missed %v", what, extra, missing)
	}
}

// TestCorpusIsExact holds the engine to the hand-written truth of every
// fixture: the in-scope files, every use of the project's own source, every
// undecided import site with its reason, and the part edges and verdict
// under one part per directory. Nothing wrong and nothing missed.
func TestCorpusIsExact(t *testing.T) {
	for _, name := range fixtureNames() {
		t.Run(name, func(t *testing.T) {
			f, tree := fixtureTree(t, name)
			x, err := archconform.Extract(tree, archconform.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			snap := x.Snapshot()
			expectSame(t, "in-scope source files", snap.Sources(), f.Expect.Sources)
			var uses, assets, unknown, unparsed, unread, constraints, notes []string
			for file, facts := range x.Files {
				if facts.Note != "" {
					notes = append(notes, file)
				}
				if facts.Problem != nil {
					switch facts.Problem.Kind {
					case archconform.KindUnread:
						unread = append(unread, file)
					default:
						unparsed = append(unparsed, file)
					}
				}
				for _, site := range facts.Imports {
					if site.Constraint != "" {
						constraints = append(constraints, file+" "+site.Spec+" "+site.Constraint)
					}
					switch {
					case site.Unknown != "":
						unknown = append(unknown, file+" "+site.Spec+" "+site.Unknown)
					case site.Asset:
						assets = append(assets, file+" -> "+site.Target)
					case site.Target != "":
						uses = append(uses, file+" -> "+site.Target)
					case site.Package != "":
						uses = append(uses, file+" -> "+site.Package)
					}
				}
			}
			join2 := func(pairs [][2]string) (out []string) {
				for _, p := range pairs {
					out = append(out, p[0]+" -> "+p[1])
				}
				return out
			}
			var wantUnknown, wantConstraints []string
			for _, u := range f.Expect.Unknown {
				wantUnknown = append(wantUnknown, strings.Join(u[:], " "))
			}
			for _, c := range f.Expect.Constraints {
				wantConstraints = append(wantConstraints, strings.Join(c[:], " "))
			}
			expectSame(t, "uses", uses, join2(f.Expect.Uses))
			expectSame(t, "asset imports", assets, join2(f.Expect.Assets))
			expectSame(t, "undecided import sites", unknown, wantUnknown)
			expectSame(t, "unparsed files", unparsed, f.Expect.Unparsed)
			expectSame(t, "unread files", unread, f.Expect.Unread)
			expectSame(t, "build constraints", constraints, wantConstraints)
			expectSame(t, "noted files", notes, f.Expect.Notes)

			report, err := archconform.CheckExtraction(PartitionContract(snap.Sources()), x)
			if err != nil {
				t.Fatal(err)
			}
			var edges []string
			for _, e := range report.Edges {
				edges = append(edges, e.File+" -> "+e.Uses)
			}
			expectSame(t, "part edges", edges, join2(f.Expect.PartEdges))
			if string(report.Status) != f.Expect.Status {
				t.Errorf("status = %s, want %s (findings %v, unknown %v)", report.Status, f.Expect.Status, report.Findings, report.Unknown)
			}
			for _, finding := range report.Findings {
				if finding.Kind == archconform.KindUnowned || finding.Kind == archconform.KindMissingPath {
					t.Errorf("the partition leaves %s", finding)
				}
			}
		})
	}
}

// TestCheckReadsTheSameTreeFromDiskAndFromGit pins that the working tree
// and its commit give the same snapshot facts.
func TestCheckReadsTheSameTreeFromDiskAndFromGit(t *testing.T) {
	for _, name := range fixtureNames() {
		f, err := loadFixture(name)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if err := materialize(f, dir); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		committed, err := commitTree(ctx, dir, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		working, err := archtree.WorkingTree(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		a, err := archconform.Extract(committed, archconform.ExtractOptions{})
		if err != nil {
			t.Fatal(err)
		}
		b, err := archconform.Extract(working, archconform.ExtractOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := fmt.Sprint(b.Snapshot().Sources()), fmt.Sprint(a.Snapshot().Sources()); got != want {
			t.Errorf("%s: working tree sources %s, commit %s", name, got, want)
		}
		for file, facts := range a.Files {
			if got, want := fmt.Sprintf("%+v", b.Files[file].Imports), fmt.Sprintf("%+v", facts.Imports); got != want {
				t.Errorf("%s: %s differs between the working tree and the commit:\n%s\n%s", name, file, got, want)
			}
		}
	}
}

// TestAdmitNamesWhatSubmitRefuses holds the admit command to the rules
// submit applies: a path listed twice names both parts, and source no part
// owns is listed.
func TestAdmitNamesWhatSubmitRefuses(t *testing.T) {
	_, tree := fixtureTree(t, "go-root")
	c := PartitionContract([]string{"tool.go", "cmd/tool/main.go", "doc/gen.go"})
	c.Components = append(c.Components, c.Components[0])
	c.Components[len(c.Components)-1].ID = "again"
	out, err := admitContract(c, tree)
	if err != nil {
		t.Fatal(err)
	}
	if out.Admitted || len(out.TiedParts) != 1 || out.TiedParts[0][2] != "again" {
		t.Fatalf("ties = %+v", out)
	}
	if got := strings.Join(out.Unowned, ","); got != "internal/text/testdata/sample.go,internal/text/text.go,third_party/forked/fork.go" {
		t.Fatalf("unowned = %s", got)
	}
	// A reference that does not resolve is refused by name too.
	c.SourceAnchors = []string{"tool.go#NoSuchSymbol", "doc/gen.go"}
	if out, err = admitContract(c, tree); err != nil || !strings.Contains(strings.Join(out.Problems, "\n"), `source anchor "tool.go#NoSuchSymbol": tool.go declares no NoSuchSymbol`) || strings.Contains(strings.Join(out.Problems, "\n"), "doc/gen.go\"") {
		t.Fatalf("problems = %v (%v)", out.Problems, err)
	}
	c.SourceAnchors = nil
	x, err := archconform.Extract(tree, archconform.ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	full, err := admitContract(PartitionContract(x.Snapshot().Sources()), tree)
	if err != nil || !full.Admitted {
		t.Fatalf("the covering partition was refused: %+v %v", full, err)
	}
}

// TestSubmitCompilesEveryFixture compiles the covering partition of every
// fixture as submit does: typed dependencies are replaced, the result agrees
// with the check on every use, and it never reads DRIFTED at its own tree.
func TestSubmitCompilesEveryFixture(t *testing.T) {
	for _, name := range fixtureNames() {
		t.Run(name, func(t *testing.T) {
			_, tree := fixtureTree(t, name)
			x, err := archconform.Extract(tree, archconform.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			draft := PartitionContract(x.Snapshot().Sources())
			draft.Compiled, draft.ExplicitDependencies = nil, false
			// A model types one dependency nothing in the code backs.
			if len(draft.Components) > 1 {
				draft.Components[0].Dependencies = []string{draft.Components[len(draft.Components)-1].ID}
			}
			out, compiled, err := submitContract(draft, tree)
			if err != nil {
				t.Fatal(err)
			}
			if !out.Admitted || out.Unbacked != 0 || out.Missing != 0 || out.Precision != 1 || out.Recall != 1 {
				t.Fatalf("compiled draft disagrees with the check: %+v", out)
			}
			if out.Status == archconform.Drifted || compiled.Compiled == nil || compiled.Compiled.Snapshot != out.Snapshot {
				t.Fatalf("status %s, mark %+v", out.Status, compiled.Compiled)
			}
			again, _, err := submitContract(compiled, tree)
			if err != nil || again.Added != 0 || again.Dropped != 0 || again.Bytes != out.Bytes {
				t.Fatalf("compiling again changed the draft: %+v %v", again, err)
			}
		})
	}
}

func TestCreateDraftsEveryFixtureWithNoModel(t *testing.T) {
	for _, name := range fixtureNames() {
		t.Run(name, func(t *testing.T) {
			_, tree := fixtureTree(t, name)
			out, draft, err := createContract(tree)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Problems) != 0 || out.DoubleListed != 0 || out.Unowned != 0 || out.Precision != 1 || out.Recall != 1 || len(out.Failures) != 0 || out.Status == archconform.Drifted {
				t.Fatalf("the draft does not hold at its own tree: %+v", out)
			}
			if out.Parts == 0 || out.Parts > archconform.SkeletonParts || out.Bytes > archconform.SkeletonBytes || out.NamingBytes > archconform.SkeletonNamingBytes {
				t.Fatalf("the draft is outside its limits: %+v", out)
			}
			if out.Grouping == nil || out.Grouping.Parts != out.Parts {
				t.Fatalf("grouping %+v for %d parts", out.Grouping, out.Parts)
			}
			for i := 0; i < 4; i++ {
				again, _, err := createContract(tree)
				if err != nil || again.Digest != out.Digest || strings.Join(again.IDs, " ") != strings.Join(out.IDs, " ") {
					t.Fatalf("run %d gave another draft: %s %v, first %s %v (%v)", i, again.Digest, again.IDs, out.Digest, out.IDs, err)
				}
			}
			// The draft is a submission like any other: compiling it again
			// changes nothing.
			resubmitted, _, err := submitContract(draft, tree)
			if err != nil || !resubmitted.Admitted || resubmitted.Added != 0 || resubmitted.Dropped != 0 || resubmitted.Bytes != out.Bytes {
				t.Fatalf("submitting the draft changed it: %+v %v", resubmitted, err)
			}
		})
	}
}

// TestCheckNoticesWhatStopsBeingTrueInEveryFixture is the mutation suite in
// small: on every fixture the import sites behind each compiled dependency
// are lines of the tree, removing them leaves the dependency in the sync
// list when the part's remaining imports are readable, and deleting the
// source of a part is a failure that names the part.
func TestCheckNoticesWhatStopsBeingTrueInEveryFixture(t *testing.T) {
	for _, name := range fixtureNames() {
		t.Run(name, func(t *testing.T) {
			f, tree := fixtureTree(t, name)
			// A symbolic link shows the lines of the file it names.
			physical := func(file string) string {
				if target, ok := f.Links[file]; ok {
					return path.Join(path.Dir(file), target)
				}
				return file
			}
			x, err := archconform.Extract(tree, archconform.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			_, compiled, err := submitContract(PartitionContract(x.Snapshot().Sources()), tree)
			if err != nil {
				t.Fatal(err)
			}
			base, err := checkContract(compiled, tree)
			if err != nil || len(base.Report.Sync) != 0 {
				t.Fatalf("base: sync %v, %v", base.Report.Sync, err)
			}
			declared := map[archconform.Pair]bool{}
			for _, v := range compiled.Components {
				for _, d := range v.Dependencies {
					declared[archconform.Pair{From: v.ID, To: d}] = true
				}
			}
			uses := archconform.UseSites(compiled, x)
			if len(uses) != len(declared) {
				t.Fatalf("%d uses listed for %d dependencies", len(uses), len(declared))
			}
			texts, err := tree.Read(tree.Files)
			if err != nil {
				t.Fatal(err)
			}
			for _, use := range uses {
				if !declared[use.Pair] {
					t.Fatalf("%s is listed and not declared", use.Pair)
				}
				// The tree without the import lines behind this use.
				blank := map[string]map[int]bool{}
				for _, site := range use.Sites {
					file := physical(site.File)
					lines := strings.Split(texts[file], "\n")
					if site.Line < 1 || site.Line > len(lines) {
						t.Fatalf("%s: site %+v is not a line of %s", use.Pair, site, file)
					}
					if blank[file] == nil {
						blank[file] = map[int]bool{}
					}
					blank[file][site.Line] = true
				}
				mutated := tree
				mutated.ReadImports = func(paths []string, visit func(file, text, unread string)) error {
					return tree.ReadImports(paths, func(file, text, unread string) {
						if drop := blank[file]; drop != nil {
							lines := strings.Split(text, "\n")
							for n := range drop {
								lines[n-1] = ""
							}
							text = strings.Join(lines, "\n")
						}
						visit(file, text, unread)
					})
				}
				after, err := checkContract(compiled, mutated)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, f := range after.Report.Sync {
					found = found || f.Kind == archconform.KindUnusedDependency && f.Part == use.From && f.Uses == use.To
				}
				// A removed line may break a multi-line import. An unread
				// file already owned by the part also prevents proving
				// that it has no remaining uses of this dependency.
				incomplete := false
				for _, f := range after.Report.Unknown {
					if f.Part == use.From && (f.Kind == archconform.KindUnread || f.Kind == archconform.KindUnparsed) {
						incomplete = true
					}
				}
				if found == incomplete {
					t.Errorf("%s: sync list = %v, incomplete evidence = %t", use.Pair, after.Report.Sync, incomplete)
				}
				if len(after.Report.Findings) != len(base.Report.Findings) {
					t.Errorf("%s: removing imports failed a rule: %+v", use.Pair, after.Report.Findings)
				}
			}
			// Every source file of one part is gone.
			var victim string
			for _, v := range compiled.Components {
				if v.SourceFiles > 0 {
					victim = v.ID
					break
				}
			}
			if victim == "" {
				return
			}
			m := archconform.NewMap(compiled)
			emptied := tree
			emptied.Files, emptied.Entries = nil, nil
			for _, f := range tree.Files {
				if m.Owner(f) != victim {
					emptied.Files = append(emptied.Files, f)
				}
			}
			for _, e := range tree.Entries {
				if m.Owner(e.Path) != victim {
					emptied.Entries = append(emptied.Entries, e)
				}
			}
			after, err := checkContract(compiled, emptied)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, f := range after.Report.Findings {
				found = found || f.Kind == archconform.KindEmptiedPart && f.Part == victim
			}
			if !found || after.Report.Status != archconform.Drifted {
				t.Fatalf("part %s was emptied: %s %+v", victim, after.Report.Status, after.Report.Findings)
			}
		})
	}
}

// TestSyncRestoresEveryFixtureWithNoModel accepts the compiled partition of
// every fixture with one dependency nothing backs and one real dependency
// left out, and lets Marshal write the next revision: the unbacked one is
// dropped, the missing one is left to the owner with its import sites, and
// once the owner allows it the revision declares exactly what the code uses.
func TestSyncRestoresEveryFixtureWithNoModel(t *testing.T) {
	for _, name := range fixtureNames() {
		t.Run(name, func(t *testing.T) {
			_, tree := fixtureTree(t, name)
			x, err := archconform.Extract(tree, archconform.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			_, accepted, err := submitContract(PartitionContract(x.Snapshot().Sources()), tree)
			if err != nil {
				t.Fatal(err)
			}
			clean, _, err := syncContract(accepted, tree, archconform.SyncOptions{})
			if err != nil || clean.Changed || len(clean.NewUses) != 0 || clean.Precision != 1 || clean.Recall != 1 {
				t.Fatalf("an unchanged fixture gives a revision: %+v %v", clean, err)
			}
			// Take one real dependency away and add one nothing backs.
			var taken, fake *archconform.Pair
			for i := range accepted.Components {
				v := &accepted.Components[i]
				if taken == nil && len(v.Dependencies) > 0 {
					taken = &archconform.Pair{From: v.ID, To: v.Dependencies[0]}
					v.Dependencies = v.Dependencies[1:]
				}
			}
			uses := map[archconform.Pair]bool{}
			for _, p := range archconform.Uses(accepted, x) {
				uses[p] = true
			}
			for i := range accepted.Components {
				for j := range accepted.Components {
					p := archconform.Pair{From: accepted.Components[i].ID, To: accepted.Components[j].ID}
					if fake == nil && i != j && !uses[p] && !strings.HasPrefix(p.To, p.From+"/") && !strings.HasPrefix(p.From, p.To+"/") {
						fake = &p
						accepted.Components[i].Dependencies = append(accepted.Components[i].Dependencies, p.To)
					}
				}
			}
			if taken == nil || fake == nil {
				t.Skip("the fixture has no dependency to take or no free pair")
			}
			out, _, err := syncContract(accepted, tree, archconform.SyncOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Dropped) != 1 || out.Dropped[0] != *fake || len(out.NewUses) != 1 || out.NewUses[0].Pair != *taken || len(out.NewUses[0].Sites) == 0 || out.Precision != 1 || out.Recall == 1 {
				t.Fatalf("revision without the owner: %+v", out)
			}
			allowed, revision, err := syncContract(accepted, tree, archconform.SyncOptions{Allow: []archconform.Pair{*taken}})
			if err != nil {
				t.Fatal(err)
			}
			if len(allowed.Problems) != 0 || len(allowed.NewUses) != 0 || allowed.Precision != 1 || allowed.Recall != 1 || len(allowed.Failures) != 0 || allowed.Sync != 0 {
				t.Fatalf("revision with the owner's allow: %+v", allowed)
			}
			if again, _, err := syncContract(revision, tree, archconform.SyncOptions{}); err != nil || again.Changed {
				t.Fatalf("the revision is not a fixed point: %+v %v", again, err)
			}
		})
	}
}
