package archconform

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func skeletonBase() projectcontext.Contract {
	return projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: projectcontext.ProjectBinding{CanonicalID: "shop", StorageID: "shop"},
		ID: "shop", Revision: 1, Purpose: NotDescribed, Invariants: []string{"Every source file belongs to exactly one part"}, ReviewedInventoryDigest: strings.Repeat("0", 64)}
}

func skeletonOf(t *testing.T, files map[string]string, opt SkeletonOptions) StructureDraft {
	t.Helper()
	x, err := Extract(memoryTree(files), ExtractOptions{Names: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Skeleton(skeletonBase(), x, opt)
	if err != nil {
		t.Fatal(err)
	}
	if problems := d.Admission.Problems(); len(problems) > 0 {
		t.Fatalf("the draft would be refused: %v", problems)
	}
	if len(d.Report.Findings) > 0 || d.Report.Status == Drifted {
		t.Fatalf("the draft does not hold at its own tree: %s %v", d.Report.Status, d.Report.Findings)
	}
	if _, err := d.Contract.Canonical(); err != nil {
		t.Fatalf("the draft is not a valid contract: %v", err)
	}
	return d
}

// skeletonParts maps every part to its paths, and lists its dependencies.
func skeletonParts(d StructureDraft) (paths map[string]string, deps map[string]string) {
	paths, deps = map[string]string{}, map[string]string{}
	for _, v := range d.Contract.Components {
		paths[v.ID] = strings.Join(v.Paths, " ")
		if len(v.Dependencies) > 0 {
			deps[v.ID] = strings.Join(v.Dependencies, " ")
		}
	}
	return paths, deps
}

func TestSkeletonDraftsTheWholeProjectFromTheTree(t *testing.T) {
	d := skeletonOf(t, compileFiles(), SkeletonOptions{})
	paths, deps := skeletonParts(d)
	wantPaths := map[string]string{
		"root": "*", "internal-api": "internal/api", "internal-fixtures": "internal/fixtures", "internal-store": "internal/store",
		"tools": "tools/*", "tools-lib": "tools/lib", "web": "web/*", "web-ui": "web/ui",
	}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Fatalf("parts = %v, want %v", paths, wantPaths)
	}
	wantDeps := map[string]string{"root": "internal-api internal-store", "internal-api": "internal-fixtures internal-store", "tools": "tools-lib", "web": "web-ui"}
	if !reflect.DeepEqual(deps, wantDeps) {
		t.Fatalf("dependencies = %v, want %v", deps, wantDeps)
	}
	if want := []string{"internal", "tools", "web"}; !reflect.DeepEqual(d.Opened, want) {
		t.Fatalf("opened %v, want the largest first: %v", d.Opened, want)
	}
	for _, v := range d.Contract.Components {
		if !strings.HasPrefix(v.Responsibility, NotDescribed+": ") {
			t.Fatalf("part %s is described by Marshal: %q", v.ID, v.Responsibility)
		}
	}
	for id, want := range map[string]string{
		"internal-api": "Not described: 2 Go files in internal/api",
		"root":         "Not described: 1 Go file at the top of the project",
		"tools":        "Not described: 1 Python file directly in tools",
	} {
		for _, v := range d.Contract.Components {
			if v.ID == id && v.Responsibility != want {
				t.Fatalf("part %s says %q, want %q", id, v.Responsibility, want)
			}
		}
	}
	if d.Contract.Compiled == nil || !d.Contract.ExplicitDependencies {
		t.Fatal("the draft is not compiled")
	}
}

func TestSkeletonIsTheSameEveryTime(t *testing.T) {
	files := compileFiles()
	first, err := json.Marshal(skeletonOf(t, files, SkeletonOptions{}).Contract)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		again, err := json.Marshal(skeletonOf(t, files, SkeletonOptions{}).Contract)
		if err != nil {
			t.Fatal(err)
		}
		if string(again) != string(first) {
			t.Fatalf("run %d gave another draft:\n%s\n%s", i, first, again)
		}
	}
}

func TestSkeletonKeepsAPackageDirectoryInOnePart(t *testing.T) {
	files := compileFiles()
	files["internal/api/v2/handler.go"] = "package v2\n"
	files["internal/api/v2/wire/wire.go"] = "package wire\n"
	d := skeletonOf(t, files, SkeletonOptions{})
	m := NewMap(d.Contract)
	owners := map[string]string{}
	for f := range files {
		if !InScope(f) {
			continue
		}
		owner := m.Owner(f)
		if owner == "" {
			t.Fatalf("%s has no part", f)
		}
		if other, seen := owners[path.Dir(f)]; seen && other != owner {
			t.Fatalf("directory %s is split between %s and %s", path.Dir(f), other, owner)
		}
		owners[path.Dir(f)] = owner
	}
}

func TestSkeletonStopsAtThePartLimit(t *testing.T) {
	d := skeletonOf(t, compileFiles(), SkeletonOptions{MaxParts: 5})
	paths, _ := skeletonParts(d)
	// Four top-level parts; internal would make six, tools makes five, and
	// web would again make six.
	want := map[string]string{"root": "*", "internal": "internal", "tools": "tools/*", "tools-lib": "tools/lib", "web": "web"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("parts = %v, want %v", paths, want)
	}
	if !reflect.DeepEqual(d.Opened, []string{"tools"}) {
		t.Fatalf("opened %v", d.Opened)
	}
}

func TestSkeletonStopsAtTheByteLimits(t *testing.T) {
	full := skeletonOf(t, compileFiles(), SkeletonOptions{})
	smaller := skeletonOf(t, compileFiles(), SkeletonOptions{MaxBytes: full.Bytes - 1})
	if smaller.Bytes >= full.Bytes || len(smaller.Contract.Components) >= len(full.Contract.Components) {
		t.Fatalf("a lower byte limit gave %d parts in %d bytes, the full draft has %d in %d", len(smaller.Contract.Components), smaller.Bytes, len(full.Contract.Components), full.Bytes)
	}
	named := skeletonOf(t, compileFiles(), SkeletonOptions{MaxNamingBytes: full.NamingBytes - 1})
	if named.NamingBytes >= full.NamingBytes || len(named.Contract.Components) >= len(full.Contract.Components) {
		t.Fatalf("a lower naming limit gave %d parts in %d bytes, the full draft has %d in %d", len(named.Contract.Components), named.NamingBytes, len(full.Contract.Components), full.NamingBytes)
	}
	raw, err := json.Marshal(full.Contract)
	if err != nil {
		t.Fatal(err)
	}
	if full.Bytes != len(raw) {
		t.Fatalf("measured %d bytes, the draft is %d", full.Bytes, len(raw))
	}
	if full.NamingBytes >= full.Bytes+len(raw)/4 || full.NamingBytes == 0 {
		t.Fatalf("naming submission of %d bytes for a draft of %d", full.NamingBytes, full.Bytes)
	}
}

func TestSkeletonCollapsesChainsAndListsBuildRoots(t *testing.T) {
	d := skeletonOf(t, map[string]string{
		"services/billing/go.mod":               "module example.com/billing\n\ngo 1.22\n",
		"services/billing/cmd/main.go":          "package main\n\nimport \"example.com/billing/internal/ledger\"\n\nfunc main() { ledger.Post() }\n",
		"services/billing/internal/ledger/l.go": "package ledger\n\nfunc Post() {}\n",
		"lib/src/main/a.py":                     "",
		"lib/src/main/deep/b.py":                "",
		"vendor-notes/readme.md":                "notes\n",
	}, SkeletonOptions{})
	paths, deps := skeletonParts(d)
	want := map[string]string{
		"lib-src-main": "lib/src/main/*", "lib-src-main-deep": "lib/src/main/deep",
		"services-billing-cmd": "services/billing/cmd", "services-billing-internal": "services/billing/internal",
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("parts = %v, want %v", paths, want)
	}
	if deps["services-billing-cmd"] != "services-billing-internal" {
		t.Fatalf("dependencies = %v", deps)
	}
	// Closed, the same two directories are listed by the top of a chain
	// and by the build root inside it.
	closed := skeletonOf(t, map[string]string{
		"services/billing/go.mod":      "module example.com/billing\n\ngo 1.22\n",
		"services/billing/cmd/main.go": "package main\n\nfunc main() {}\n",
		"services/billing/api/api.go":  "package api\n",
		"lib/src/main/a.py":            "",
		"lib/src/main/deep/b.py":       "",
	}, SkeletonOptions{MaxParts: 2})
	paths, _ = skeletonParts(closed)
	if want := map[string]string{"lib": "lib", "services-billing": "services/billing"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("closed parts = %v, want %v", paths, want)
	}
}

func TestSkeletonMergesTheSmallestDirectoriesOfAWideProject(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 12; i++ {
		for j := 0; j <= i; j++ {
			files[fmt.Sprintf("d%02d/f%d.py", i, j)] = ""
		}
	}
	d := skeletonOf(t, files, SkeletonOptions{MaxParts: 5})
	paths, _ := skeletonParts(d)
	if len(paths) != 5 {
		t.Fatalf("parts = %v", paths)
	}
	// The four largest stay; the eight smallest share the last part.
	for _, id := range []string{"d11", "d10", "d09", "d08"} {
		if paths[id] != id {
			t.Fatalf("parts = %v, want %s kept", paths, id)
		}
	}
	if got := strings.Fields(paths["rest"]); len(got) != 8 || got[0] != "d00" || got[7] != "d07" {
		t.Fatalf("rest = %v", paths["rest"])
	}
	m := NewMap(d.Contract)
	for f := range files {
		if m.Owner(f) == "" {
			t.Fatalf("%s has no part", f)
		}
	}
}

func TestSkeletonIdentifiersAreDrawableAndUnique(t *testing.T) {
	d := skeletonOf(t, map[string]string{
		"a-b/x.py": "", "a/b/y.py": "", "a/c d/z.py": "", "root/r.py": "", "top.py": "",
	}, SkeletonOptions{})
	paths, _ := skeletonParts(d)
	want := map[string]string{"a-b": "a-b", "a-b-2": "a/b", "a-c_d": "a/c d", "root": "*", "root-2": "root"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("parts = %v, want %v", paths, want)
	}
	drawable := regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	for id := range paths {
		if !drawable.MatchString(id) {
			t.Fatalf("identifier %q cannot be drawn", id)
		}
	}
}

func TestSkeletonOfAProjectWithNoSource(t *testing.T) {
	x, err := Extract(memoryTree(map[string]string{"README.md": "# nothing\n"}), ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Skeleton(skeletonBase(), x, SkeletonOptions{}); !errors.Is(err, ErrNoSource) {
		t.Fatalf("err = %v", err)
	}
}

func TestGroupingShowsACoarseContract(t *testing.T) {
	fine := skeletonOf(t, compileFiles(), SkeletonOptions{}).Report.Grouping
	if fine == nil || fine.Parts != 8 || fine.Files != 10 || fine.LargestPart != "internal-api" || fine.LargestFiles != 2 || fine.DirectoryUses != 6 || fine.CrossingUses != 6 {
		t.Fatalf("fine grouping = %+v", fine)
	}
	coarse := compileShop(t, compiled(part("cli", "*"), part("internal", "internal"), part("web", "web"), part("tools", "tools")), compileFiles()).Report.Grouping
	if coarse == nil || coarse.Parts != 4 || coarse.Files != 10 || coarse.LargestPart != "internal" || coarse.LargestFiles != 4 || coarse.DirectoryUses != 6 || coarse.CrossingUses != 2 {
		t.Fatalf("coarse grouping = %+v", coarse)
	}
}

func TestSkeletonOwnsLiteralStarDirectory(t *testing.T) {
	for _, f := range []string{"*/a.go", "a/*/p.go"} {
		t.Run(f, func(t *testing.T) {
			files := map[string]string{"go.mod": "module example.org/app\n", f: "package p\n"}
			// A manifest at the nested directory makes it the listed build root.
			if f == "a/*/p.go" {
				files["a/*/go.mod"] = "module example.org/app/p\n"
			}
			d := skeletonOf(t, files, SkeletonOptions{})
			if len(d.Contract.Components) != 1 || d.Contract.Components[0].SourceFiles != 1 || !strings.Contains(d.Contract.Components[0].Responsibility, path.Dir(f)) {
				t.Fatalf("components %+v", d.Contract.Components)
			}
		})
	}
}
