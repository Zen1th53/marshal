package constitution_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// Marshal is built as rings, and a ring may rely only on itself and on the
// rings inside it. This file gives every package a ring and fails when an
// import points outwards.
//
// To add a package, add a row to ringTable. To remove one of the old outward
// imports, delete the import and name it in retiredExceptions.
type ring int

const (
	// ringCore is fixed law, typed schemas and the store's authority check.
	ringCore ring = 1
	// ringAI decides managed settings from measured facts.
	ringAI ring = 2
	// ringHarness drives the engines: processes, providers, plans, checks.
	ringHarness ring = 3
	// Ring 4 is what the user adds. It holds no Go package.

	// ringSurface is the terminal UI, the Web Board and the command line.
	ringSurface ring = 5
	// ringTestOnly packages may import anything and are never shipped.
	ringTestOnly ring = 6
	// ringTools are development programs. They may import anything too.
	ringTools ring = 7
)

// ringRow places one package, or a whole subtree when path ends in "/*".
type ringRow struct {
	path string
	ring ring
	// only narrows the ring rule to these packages. Nil means the ring rule
	// alone; an empty list means the standard library alone. The words
	// "@core" and "@surface" stand for every package of that ring.
	only []string
}

// ringTable covers every Go package of the module. Paths are relative to
// internal/, except for cmd/ and tools/. A row may exist before its package.
var ringTable = []ringRow{
	{path: "auth", ring: ringCore},
	{path: "authz", ring: ringCore},
	{path: "capability", ring: ringCore},
	{path: "constitution", ring: ringCore},
	{path: "dag", ring: ringCore},
	{path: "events", ring: ringCore},
	{path: "evidence", ring: ringCore},
	{path: "gate", ring: ringCore},
	{path: "learning", ring: ringCore},
	{path: "model", ring: ringCore},
	{path: "optimization", ring: ringCore},
	{path: "policy", ring: ringCore},
	{path: "policytest", ring: ringCore},
	{path: "projectid", ring: ringCore},
	{path: "protocol", ring: ringCore},
	{path: "redaction", ring: ringCore},
	{path: "risk", ring: ringCore},
	{path: "secrets", ring: ringCore},
	{path: "settingscatalog", ring: ringCore},
	{path: "setuphint", ring: ringCore, only: []string{}},
	{path: "statepath", ring: ringCore},
	{path: "store", ring: ringCore},
	{path: "trustcontent", ring: ringCore},
	{path: "verification", ring: ringCore},

	{path: "autolayer/*", ring: ringAI, only: []string{"@core", "autolayer/*"}},

	{path: "acpadapter", ring: ringHarness, only: []string{"processgroup", "workerenv"}},
	{path: "adapter", ring: ringHarness},
	{path: "adapter/antigravity", ring: ringHarness},
	{path: "adapter/claude", ring: ringHarness},
	{path: "adapter/codex", ring: ringHarness},
	{path: "adapter/opencode", ring: ringHarness},
	{path: "adapter/provider", ring: ringHarness},
	{path: "adapter/providers", ring: ringHarness},
	{path: "alignment", ring: ringHarness},
	{path: "api", ring: ringHarness},
	// app joins the rings, so it may use all of the inner ones. It still may
	// not import a surface.
	{path: "app", ring: ringHarness},
	{path: "app/control", ring: ringHarness},
	{path: "archconform", ring: ringHarness},
	{path: "architecturecodec", ring: ringHarness},
	{path: "architecturereview", ring: ringHarness},
	{path: "architectureworkspace", ring: ringHarness},
	{path: "archtree", ring: ringHarness},
	{path: "artifact", ring: ringHarness},
	{path: "boardevents", ring: ringHarness},
	{path: "browser", ring: ringHarness},
	{path: "bugreport", ring: ringHarness},
	{path: "buildversion", ring: ringHarness},
	{path: "bundle", ring: ringHarness},
	{path: "cell", ring: ringHarness},
	{path: "centreproc", ring: ringHarness},
	{path: "chattransport/*", ring: ringHarness, only: []string{
		"@core", "centreproc", "chattransport/*", "codexconfig", "processgroup", "usage", "workerlaunch"}},
	{path: "cloud", ring: ringHarness},
	{path: "codeevidence", ring: ringHarness},
	{path: "codexconfig", ring: ringHarness, only: []string{}},
	{path: "collaboration", ring: ringHarness},
	{path: "crashsend", ring: ringHarness},
	{path: "doctor", ring: ringHarness},
	{path: "egm", ring: ringHarness},
	{path: "epistemic", ring: ringHarness},
	{path: "execution", ring: ringHarness},
	{path: "goalintake", ring: ringHarness},
	{path: "harness", ring: ringHarness},
	{path: "hostgit", ring: ringHarness},
	{path: "hostlog", ring: ringHarness, only: []string{"@core"}},
	{path: "hostwatch", ring: ringHarness},
	{path: "httpsrv", ring: ringHarness},
	{path: "interpretation", ring: ringHarness},
	{path: "isolatedhome", ring: ringHarness, only: []string{}},
	{path: "legacycentre", ring: ringHarness, only: []string{"isolatedhome", "processgroup", "projectid", "statepath"}},
	{path: "legal", ring: ringHarness},
	{path: "marshal", ring: ringHarness},
	{path: "marshal/driver", ring: ringHarness},
	{path: "marshal/driver/acpworker", ring: ringHarness, only: []string{"chattransport", "chattransport/acp"}},
	{path: "marshal/driver/openacp", ring: ringHarness, only: []string{
		"@core", "chattransport/*", "execution", "marshal", "marshal/driver", "opencodecli", "worker", "workerenv", "workerlaunch"}},
	{path: "marshalsteps", ring: ringHarness},
	{path: "mcp", ring: ringHarness},
	{path: "measure", ring: ringHarness, only: []string{"processgroup"}},
	{path: "memo", ring: ringHarness, only: []string{}},
	{path: "memory/artifactref", ring: ringHarness},
	{path: "memory/conflict", ring: ringHarness},
	{path: "memory/extract", ring: ringHarness},
	{path: "memory/importer", ring: ringHarness},
	{path: "memory/index/graph", ring: ringHarness},
	{path: "memory/index/lexical", ring: ringHarness},
	{path: "memory/portable", ring: ringHarness},
	{path: "memory/retrieval/cache", ring: ringHarness},
	{path: "memory/security", ring: ringHarness},
	{path: "memory/working", ring: ringHarness},
	{path: "memory/writeback", ring: ringHarness},
	{path: "nativehistory", ring: ringHarness},
	{path: "netpolicy", ring: ringHarness},
	{path: "opencodecli", ring: ringHarness},
	{path: "permission", ring: ringHarness},
	{path: "plan", ring: ringHarness},
	{path: "processgroup", ring: ringHarness, only: []string{"@core", "workerlaunch"}},
	{path: "project", ring: ringHarness},
	{path: "projectcontext", ring: ringHarness},
	{path: "projectknowledge", ring: ringHarness},
	{path: "proposalmcp", ring: ringHarness},
	{path: "ratelimit", ring: ringHarness},
	{path: "reinjection", ring: ringHarness},
	{path: "reportbuild", ring: ringHarness},
	{path: "resources", ring: ringHarness},
	{path: "router", ring: ringHarness},
	{path: "sandbox", ring: ringHarness},
	{path: "sessionmcp", ring: ringHarness},
	{path: "startup", ring: ringHarness},
	{path: "update", ring: ringHarness},
	{path: "usage", ring: ringHarness},
	{path: "verify/quorum", ring: ringHarness},
	{path: "viewdata", ring: ringHarness},
	{path: "worker", ring: ringHarness},
	{path: "workerenv", ring: ringHarness},
	{path: "workerlaunch", ring: ringHarness},
	{path: "workerlog", ring: ringHarness, only: []string{"@core"}},
	{path: "workerterminal", ring: ringHarness},
	{path: "worktree", ring: ringHarness},

	{path: "board/setup", ring: ringSurface},
	{path: "board/vm", ring: ringSurface},
	{path: "cli", ring: ringSurface},
	{path: "cmd/marshal", ring: ringSurface},
	{path: "tui", ring: ringSurface},
	{path: "tui/board/anim", ring: ringSurface},
	{path: "tui/board/console", ring: ringSurface},
	{path: "tui/board/layout", ring: ringSurface},
	{path: "tui/board/model", ring: ringSurface},
	{path: "tui/board/widgets/chat", ring: ringSurface},
	{path: "tui/board/widgets/inbox", ring: ringSurface},
	{path: "tui/board/widgets/lanes", ring: ringSurface},
	{path: "webboard", ring: ringSurface},
	{path: "whatsnew", ring: ringSurface, only: []string{}},

	{path: "app/scriptadapters", ring: ringTestOnly},
	{path: "chattransport/acp/acptest", ring: ringTestOnly},
	{path: "chattransport/acp/acptest/cliagent", ring: ringTestOnly},
	{path: "chattransport/sessiontest", ring: ringTestOnly},
	{path: "integration", ring: ringTestOnly},
	{path: "testutil/processcheck", ring: ringTestOnly},
	{path: "testutil/ptyharness", ring: ringTestOnly},
	{path: "testutil/racedetector", ring: ringTestOnly},
	{path: "testutil/testgit", ring: ringTestOnly},
	{path: "testutil/tmuxshim", ring: ringTestOnly},

	{path: "tools/*", ring: ringTools},
}

// reachRule bans targets at any depth, listed exceptions included.
type reachRule struct{ from, never []string }

var reachRules = []reachRule{
	{from: []string{"@core", "workerlog"}, never: []string{"app/*", "@surface"}},
	{from: []string{"autolayer/*"}, never: []string{"app/*", "@surface"}},
	{from: []string{"hostlog"}, never: []string{"app/*", "@surface", "adapter/*", "chattransport/*"}},
}

// ringException is one outward import that existed when the rule was made.
type ringException struct{ from, to, edition string }

const (
	bothEditions    = "both"
	defaultEdition  = "default"
	governedEdition = "governed"
)

// frozenExceptions is history: it is never edited, and frozenDigest pins it.
// An entry that is no longer needed moves to retiredExceptions.
var frozenExceptions = []ringException{
	{"constitution", "marshal", bothEditions},
	{"projectid", "hostgit", bothEditions},
	{"settingscatalog", "adapter/provider", bothEditions},
	{"settingscatalog", "marshal", bothEditions},
	{"store", "archconform", bothEditions},
	{"store", "architecturecodec", bothEditions},
	{"store", "architectureworkspace", bothEditions},
	{"store", "cell", bothEditions},
	{"store", "marshal", bothEditions},
	{"store", "memory/security", bothEditions},
	{"store", "netpolicy", bothEditions},
	{"store", "permission", defaultEdition},
	{"store", "plan", bothEditions},
	{"store", "projectcontext", bothEditions},
	{"store", "viewdata", bothEditions},
}

const frozenDigest = "f860a17ffcbc5a3f382842b7225b6019ad314d5dc5a4a164cf13ac6819ee0a96"

// retiredExceptions only grows. An import listed here may not come back.
var retiredExceptions = []ringException{}

type ringRules struct {
	rows            []ringRow
	reach           []reachRule
	frozen, retired []ringException
}

func currentRules() ringRules {
	return ringRules{ringTable, reachRules, frozenExceptions, retiredExceptions}
}

func inSubtree(pattern, pkg string) bool {
	base, subtree := strings.CutSuffix(pattern, "/*")
	return pkg == base || subtree && strings.HasPrefix(pkg, base+"/")
}

// row returns the most specific row for a package.
func (r ringRules) row(pkg string) (ringRow, bool) {
	var best ringRow
	found := false
	for _, row := range r.rows {
		if row.path == pkg {
			return row, true
		}
		if inSubtree(row.path, pkg) && len(row.path) > len(best.path) {
			best, found = row, true
		}
	}
	return best, found
}

func (r ringRules) matches(patterns []string, pkg string) bool {
	row, _ := r.row(pkg)
	for _, pattern := range patterns {
		switch pattern {
		case "@core":
			if row.ring == ringCore {
				return true
			}
		case "@surface":
			if row.ring == ringSurface {
				return true
			}
		default:
			if inSubtree(pattern, pkg) {
				return true
			}
		}
	}
	return false
}

// refusal says why one direct import is not allowed, or returns "".
func (r ringRules) refusal(from ringRow, to string, external bool) string {
	if external {
		if from.only != nil && len(from.only) == 0 {
			return "may use the standard library only"
		}
		return ""
	}
	target, known := r.row(to)
	switch {
	case !known, from.ring == ringTestOnly, from.ring == ringTools:
		return "" // an unknown package is reported once, on its own
	case target.ring == ringTestOnly:
		return "is shipped code and may not use a test-only package"
	case target.ring == ringTools:
		return "is shipped code and may not use a development tool"
	case target.ring > from.ring:
		return fmt.Sprintf("is in ring %d and may not use ring %d", from.ring, target.ring)
	case from.only != nil && !r.matches(from.only, to):
		return fmt.Sprintf("may use only %v", from.only)
	}
	return ""
}

// importGraph is what one edition imports on one operating system.
type importGraph struct {
	edition, goos string
	imports       map[string][]string // package -> imported packages
	external      map[string][]string // package -> imports from other modules
}

func editionKeys(entries []ringException) map[ringException]bool {
	keys := map[ringException]bool{}
	for _, entry := range entries {
		if entry.edition == bothEditions {
			keys[ringException{entry.from, entry.to, defaultEdition}] = true
			keys[ringException{entry.from, entry.to, governedEdition}] = true
		} else {
			keys[entry] = true
		}
	}
	return keys
}

// problems lists everything that breaks the rules in the given graphs.
func (r ringRules) problems(graphs []importGraph) []string {
	found := map[string]bool{}
	report := func(format string, args ...any) { found[fmt.Sprintf(format, args...)] = true }

	allowed := editionKeys(r.frozen)
	for key := range editionKeys(r.retired) {
		if !allowed[key] {
			report("retired exception %s -> %s (%s) was never in the frozen list", key.from, key.to, key.edition)
		}
		delete(allowed, key)
	}
	used := map[ringException]bool{}

	for _, graph := range graphs {
		for from, imports := range graph.imports {
			row, known := r.row(from)
			if !known {
				report("package %s has no ring: add a row to ringTable", from)
				continue
			}
			for _, to := range graph.external[from] {
				if why := r.refusal(row, to, true); why != "" {
					report("%s -> %s (%s): %s %s", from, to, graph.edition, from, why)
				}
			}
			for _, to := range imports {
				why := r.refusal(row, to, false)
				if why == "" {
					continue
				}
				key := ringException{from, to, graph.edition}
				if allowed[key] {
					used[key] = true
					continue
				}
				report("%s -> %s (%s): %s %s", from, to, graph.edition, from, why)
			}
			for _, rule := range r.reach {
				if !r.matches(rule.from, from) {
					continue
				}
				if path := r.pathTo(graph, from, rule.never); path != nil {
					report("%s (%s): %s may never reach %s, not even indirectly",
						strings.Join(path, " -> "), graph.edition, from, path[len(path)-1])
				}
			}
		}
	}
	for key := range allowed {
		if !used[key] {
			report("exception %s -> %s (%s) is no longer needed: add it to retiredExceptions", key.from, key.to, key.edition)
		}
	}
	list := make([]string, 0, len(found))
	for problem := range found {
		list = append(list, problem)
	}
	sort.Strings(list)
	return list
}

// pathTo returns a shortest import path from a package to a banned one.
func (r ringRules) pathTo(graph importGraph, from string, banned []string) []string {
	parent := map[string]string{from: ""}
	for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
		for _, next := range graph.imports[queue[0]] {
			if _, seen := parent[next]; seen {
				continue
			}
			parent[next] = queue[0]
			if r.matches(banned, next) {
				path := []string{next}
				for at := queue[0]; at != ""; at = parent[at] {
					path = append(path, at)
				}
				slices.Reverse(path)
				return path
			}
			queue = append(queue, next)
		}
	}
	return nil
}

// scanImports reads the shipped (non-test) imports of every package below
// root, for both editions on every kind of system Marshal has files for. One
// run therefore checks the edition and the system it is not running on too.
func scanImports(root, module string) ([]importGraph, error) {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		if path != root {
			name := entry.Name()
			if name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir // another module
			}
		}
		dirs = append(dirs, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var graphs []importGraph
	for _, edition := range []string{defaultEdition, governedEdition} {
		for _, goos := range []string{"linux", "darwin", "windows"} {
			ctx := build.Default
			ctx.GOOS, ctx.GOARCH = goos, "amd64"
			ctx.CgoEnabled = true
			ctx.BuildTags, ctx.ToolTags = nil, nil
			if edition == governedEdition {
				ctx.BuildTags = []string{"governed"}
			}
			graph := importGraph{edition, goos, map[string][]string{}, map[string][]string{}}
			for _, dir := range dirs {
				found, err := ctx.ImportDir(dir, 0)
				var none *build.NoGoError
				if errors.As(err, &none) {
					continue
				}
				if err != nil {
					return nil, fmt.Errorf("%s (%s, %s): %w", dir, edition, goos, err)
				}
				rel, err := filepath.Rel(root, dir)
				if err != nil {
					return nil, err
				}
				pkg := strings.TrimPrefix(filepath.ToSlash(rel), "internal/")
				graph.imports[pkg] = nil
				for _, path := range found.Imports {
					if own, ok := strings.CutPrefix(path, module+"/"); ok {
						graph.imports[pkg] = append(graph.imports[pkg], strings.TrimPrefix(own, "internal/"))
					} else if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
						graph.external[pkg] = append(graph.external[pkg], path)
					}
				}
			}
			graphs = append(graphs, graph)
		}
	}
	return graphs, nil
}

func scanMarshal(t *testing.T) []importGraph {
	t.Helper()
	graphs, err := scanImports(filepath.Join("..", ".."), "github.com/Zen1th53/marshal")
	if err != nil {
		t.Fatal(err)
	}
	return graphs
}

func TestPackagesImportOnlyInwardRings(t *testing.T) {
	graphs := scanMarshal(t)
	for _, graph := range graphs {
		for _, pkg := range []string{"constitution", "store", "app", "tui", "webboard", "cmd/marshal"} {
			if len(graph.imports[pkg]) == 0 {
				t.Fatalf("the scan found no imports of %s (%s, %s), so it proves nothing", pkg, graph.edition, graph.goos)
			}
		}
	}
	for _, problem := range currentRules().problems(graphs) {
		t.Error(problem)
	}
}

func TestRingTableIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, row := range ringTable {
		if seen[row.path] {
			t.Errorf("%s has two rows", row.path)
		}
		seen[row.path] = true
		if row.ring < ringCore || row.ring > ringTools || row.ring == 4 {
			t.Errorf("%s has no valid ring", row.path)
		}
	}
}

// The list of old outward imports may only shrink. Swapping one entry for
// another keeps its length, so its content is pinned instead.
func TestRingExceptionsOnlyShrink(t *testing.T) {
	if got := exceptionDigest(frozenExceptions); got != frozenDigest {
		t.Fatalf("frozenExceptions changed (%s). It is never edited: fix a new outward import instead, and name a removed one in retiredExceptions", got)
	}
	grown := append(slices.Clone(frozenExceptions), ringException{"model", "app", bothEditions})
	swapped := slices.Clone(frozenExceptions)
	swapped[0] = ringException{"model", "app", bothEditions}
	widened := slices.Clone(frozenExceptions)
	for i := range widened {
		widened[i].edition = bothEditions
	}
	for name, list := range map[string][]ringException{"grown": grown, "swapped": swapped, "widened": widened} {
		if exceptionDigest(list) == frozenDigest {
			t.Errorf("a %s exception list was accepted", name)
		}
	}
}

func exceptionDigest(list []ringException) string {
	lines := make([]string, 0, len(list))
	for _, entry := range list {
		lines = append(lines, entry.from+" "+entry.to+" "+entry.edition)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// An outward import planted into the real tree must be the only problem found.
func TestPlantedImportInRealTreeIsRefused(t *testing.T) {
	graphs := scanMarshal(t)
	for i := range graphs {
		if graphs[i].edition == governedEdition && graphs[i].goos == "darwin" {
			graphs[i].imports["capability"] = append(graphs[i].imports["capability"], "worker")
		}
	}
	want := "capability -> worker (governed): capability is in ring 1 and may not use ring 3"
	if got := currentRules().problems(graphs); !slices.Equal(got, []string{want}) {
		t.Fatalf("problems = %q, want only %q", got, want)
	}
}

// Each case writes a small module to disk and runs the real scan with the real
// table on it, so build tags, file names and test files are read as Go does.
func TestForbiddenImportsAreRefused(t *testing.T) {
	const module = "example.test/planted"
	source := func(header string, imports ...string) string {
		text := header + "package planted\n"
		for _, path := range imports {
			text += fmt.Sprintf("import _ %q\n", path)
		}
		return text
	}
	in := func(pkg string) string { return module + "/internal/" + pkg }
	type tree map[string]string
	cases := []struct {
		name            string
		files           tree
		frozen, retired []ringException
		want            []string
	}{
		{name: "inward imports are fine", files: tree{
			"internal/model/a.go":           source("", "fmt"),
			"internal/autolayer/cards/a.go": source("", in("model")),
			"internal/app/a.go":             source("", in("autolayer/cards"), in("hostlog"), in("workerlog")),
			"internal/hostlog/a.go":         source("", in("model")),
			"internal/workerlog/a.go":       source("", in("model"), "golang.org/x/sys/unix"),
			"internal/tui/a.go":             source("", in("app"), in("model")),
			"cmd/marshal/a.go":              source("", in("tui")),
		}},
		{name: "outward import", files: tree{
			"internal/model/a.go": source("", in("worker")),
		}, want: []string{
			"model -> worker (default): model is in ring 1 and may not use ring 3",
			"model -> worker (governed): model is in ring 1 and may not use ring 3",
		}},
		{name: "only in the governed edition", files: tree{
			"internal/worker/a.go": source("//go:build governed\n\n", in("tui")),
		}, want: []string{"worker -> tui (governed): worker is in ring 3 and may not use ring 5"}},
		{name: "only in the default edition", files: tree{
			"internal/worker/a.go": source("//go:build !governed\n\n", in("tui")),
		}, want: []string{"worker -> tui (default): worker is in ring 3 and may not use ring 5"}},
		{name: "only on one system", files: tree{
			"internal/worker/a.go":        source(""),
			"internal/worker/a_darwin.go": source("//go:build governed\n\n", in("webboard")),
			"internal/usage/a_linux.go":   source("//go:build governed\n\n", in("webboard")),
		}, want: []string{
			"usage -> webboard (governed): usage is in ring 3 and may not use ring 5",
			"worker -> webboard (governed): worker is in ring 3 and may not use ring 5",
		}},
		{name: "unknown package", files: tree{
			"internal/surprise/a.go": source("", in("model")),
		}, want: []string{"package surprise has no ring: add a row to ringTable"}},
		{name: "test files may import anything", files: tree{
			"internal/model/a.go":      source(""),
			"internal/model/a_test.go": source("", in("app"), in("testutil/ptyharness")),
		}},
		{name: "shipped code with test-only and tool packages", files: tree{
			"internal/chattransport/a.go":          source("//go:build governed\n\n", in("chattransport/sessiontest")),
			"internal/tui/a.go":                    source("//go:build governed\n\n", in("testutil/ptyharness")),
			"internal/app/a.go":                    source("//go:build governed\n\n", module+"/tools/helper"),
			"internal/testutil/ptyharness/free.go": source("", in("tui")),
			"tools/helper/free.go":                 source("", in("testutil/ptyharness")),
		}, want: []string{
			"app -> tools/helper (governed): app is shipped code and may not use a development tool",
			"chattransport -> chattransport/sessiontest (governed): chattransport is shipped code and may not use a test-only package",
			"tui -> testutil/ptyharness (governed): tui is shipped code and may not use a test-only package",
		}},
		{name: "narrower rules for new packages", files: tree{
			"internal/setuphint/a.go":              source("//go:build governed\n\n", "os", in("model"), "golang.org/x/sys/unix"),
			"internal/workerlog/a.go":              source("//go:build governed\n\n", in("processgroup")),
			"internal/chattransport/acp/a.go":      source("//go:build governed\n\n", in("hostlog"), in("chattransport")),
			"internal/marshal/driver/openacp/a.go": source("//go:build governed\n\n", in("usage"), in("workerlaunch")),
			"internal/processgroup/a.go":           source("//go:build governed\n\n", in("usage")),
			"internal/legacycentre/a.go":           source("//go:build governed\n\n", in("usage"), in("statepath")),
			"internal/autolayer/decide/a.go":       source("//go:build governed\n\n", in("usage"), in("autolayer/cards")),
		}, want: []string{
			"autolayer/decide -> usage (governed): autolayer/decide is in ring 2 and may not use ring 3",
			"chattransport/acp -> hostlog (governed): chattransport/acp may use only [@core centreproc chattransport/* codexconfig processgroup usage workerlaunch]",
			"legacycentre -> usage (governed): legacycentre may use only [isolatedhome processgroup projectid statepath]",
			"marshal/driver/openacp -> usage (governed): marshal/driver/openacp may use only [@core chattransport/* execution marshal marshal/driver opencodecli worker workerenv workerlaunch]",
			"processgroup -> usage (governed): processgroup may use only [@core workerlaunch]",
			"setuphint -> golang.org/x/sys/unix (governed): setuphint may use the standard library only",
			"setuphint -> model (governed): setuphint may use only []",
			"workerlog -> processgroup (governed): workerlog may use only [@core]",
		}},
		{name: "a listed exception carries nobody to a banned package", files: tree{
			"internal/hostlog/a.go":          source("//go:build !governed\n\n", in("settingscatalog")),
			"internal/settingscatalog/a.go":  source("//go:build !governed\n\n", in("adapter/provider")),
			"internal/adapter/provider/a.go": source(""),
		}, frozen: []ringException{
			{"settingscatalog", "adapter/provider", defaultEdition},
		}, want: []string{
			"hostlog -> settingscatalog -> adapter/provider (default): hostlog may never reach adapter/provider, not even indirectly",
		}},
		{name: "core never reaches app through an exception", files: tree{
			"internal/store/a.go": source("//go:build governed\n\n", in("plan")),
			"internal/plan/a.go":  source("//go:build governed\n\n", in("app/control")),
		}, frozen: []ringException{{"store", "plan", governedEdition}}, want: []string{
			"store -> plan -> app/control (governed): store may never reach app/control, not even indirectly",
		}},
		{name: "an exception holds for its edition only", files: tree{
			"internal/store/a.go": source("", in("permission")),
		}, frozen: []ringException{{"store", "permission", defaultEdition}}, want: []string{
			"store -> permission (governed): store is in ring 1 and may not use ring 3",
		}},
		{name: "an unused exception must go", files: tree{
			"internal/store/a.go": source("//go:build !governed\n\n", in("permission")),
		}, frozen: []ringException{{"store", "permission", bothEditions}}, want: []string{
			"exception store -> permission (governed) is no longer needed: add it to retiredExceptions",
		}},
		{name: "a retired exception stays gone", files: tree{
			"internal/store/a.go": source("//go:build governed\n\n", in("permission")),
		}, frozen: []ringException{{"store", "permission", bothEditions}},
			retired: []ringException{{"store", "permission", bothEditions}, {"store", "plan", defaultEdition}},
			want: []string{
				"retired exception store -> plan (default) was never in the frozen list",
				"store -> permission (governed): store is in ring 1 and may not use ring 3",
			}},
		{name: "another module inside the tree is left alone", files: tree{
			"third_party/other/go.mod": "module example.test/other\n",
			"third_party/other/a.go":   source(""),
			"internal/model/a.go":      source(""),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, text := range tc.files {
				path := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			graphs, err := scanImports(root, module)
			if err != nil {
				t.Fatal(err)
			}
			got := ringRules{ringTable, reachRules, tc.frozen, tc.retired}.problems(graphs)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("problems:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}
