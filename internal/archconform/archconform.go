// Package archconform checks code against the accepted project architecture:
// every changed file belongs to a part, a task stays inside its parts, and
// code only uses another part the architecture says it depends on. Imports
// are read for Go, TypeScript/JavaScript and Python, with comments and string
// literals masked first (Go through its own parser). It reads source text
// only and never runs anything. The package is edition-neutral.
package archconform

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Finding kinds. A failed rule makes a check DRIFTED; an undecided one
// (an unknown) makes it PARTIAL.
const (
	KindUnowned              = "unowned"
	KindOwnershipTie         = "ownership_tie"
	KindInvalidHierarchy     = "invalid_hierarchy"
	KindOutsideTask          = "outside_task"
	KindUndeclaredDependency = "undeclared_dependency"
	KindMissingAnchor        = "missing_anchor"

	KindUnparsed           = "unparsed"            // the import section did not parse
	KindUnread             = "unread"              // the file could not be read (too large, not a file)
	KindNoAdapter          = "no_adapter"          // a source language whose imports are not read
	KindNoGoModule         = "no_go_module"        // Go source with no go.mod to resolve its imports
	KindLegacyDependencies = "legacy_dependencies" // a legacy contract declares no dependency at all
	KindUnimplemented      = "unimplemented"       // an active part has no file
	KindUnverifiedAnchor   = "unverified_anchor"   // a source anchor that names no path
	KindUnresolvedImport   = "unresolved_import"   // an import that may name the project's own code but is not resolved yet
	KindExcludedSource     = "excluded_source"     // source excluded by a compiled scope rule
	KindSkippedSource      = "skipped_source"      // source under a build, dist, third_party or dot directory, not held to the ownership rule

	// KindMissingPath is a path an active part of a compiled contract
	// declares that matches no file of the tree.
	KindMissingPath = "missing_path"

	// KindEmptiedPart is a failure: a part the accepted architecture
	// counted source files in owns none now.
	KindEmptiedPart = "emptied_part"
	// KindUnusedDependency is a sync item, never a failure or an unknown:
	// an accepted dependency no import uses any more.
	KindUnusedDependency = "unused_dependency"
)

// Finding is one place where code and architecture disagree, or where a
// rule could not be decided.
type Finding struct {
	Kind      string `json:"kind"`
	File      string `json:"file,omitempty"`
	Part      string `json:"part,omitempty"`
	Uses      string `json:"uses,omitempty"`       // the part used without a declared dependency
	Import    string `json:"import,omitempty"`     // the import that uses it
	TaskParts string `json:"task_parts,omitempty"` // for outside_task
	Reason    string `json:"reason,omitempty"`     // for anchors and unknowns
	Line      int    `json:"line,omitempty"`       // the line of an import site
	// Shared names every part the used file belongs to when it holds more
	// than one: the use is reported only when none of them may be used.
	Shared []string `json:"shared,omitempty"`
	// Target is the repository path the import names.
	Target string `json:"target,omitempty"`
	// Constraint is the build constraint of the importing file, when the
	// use exists only in some builds.
	Constraint string `json:"constraint,omitempty"`
}

func (f Finding) String() string {
	switch f.Kind {
	case KindUnowned:
		return fmt.Sprintf("%s belongs to no part of the architecture", f.File)
	case KindOwnershipTie, KindInvalidHierarchy:
		return f.Reason
	case KindOutsideTask:
		return fmt.Sprintf("%s belongs to part %s, outside this task's parts (%s)", f.File, f.Part, f.TaskParts)
	case KindUndeclaredDependency:
		text := fmt.Sprintf("%s in part %s uses part %s (%s), but the architecture declares no %s → %s dependency", f.File, f.Part, f.Uses, f.Import, f.Part, f.Uses)
		if f.Constraint != "" {
			text += " (only in builds with " + f.Constraint + ")"
		}
		if len(f.Shared) > 1 {
			text += fmt.Sprintf("; %s is shared by parts %s, and %s depends on none of them", f.Target, strings.Join(f.Shared, ", "), f.Part)
		}
		return text
	case KindMissingAnchor:
		return fmt.Sprintf("source anchor %q does not resolve: %s", f.File, f.Reason)
	case KindUnparsed:
		return fmt.Sprintf("%s: imports could not be read: %s", f.File, f.Reason)
	case KindUnread:
		return fmt.Sprintf("%s could not be read: %s", f.File, f.Reason)
	case KindNoAdapter:
		return fmt.Sprintf("%s: Marshal does not read %s imports yet", f.File, f.Reason)
	case KindNoGoModule:
		if f.Reason != "" {
			return fmt.Sprintf("%s: %s", f.File, f.Reason)
		}
		return fmt.Sprintf("%s: no go.mod resolves its imports", f.File)
	case KindLegacyDependencies:
		return "the accepted architecture declares no dependency and predates explicit allow-lists: uses of another part already in the code are only recorded, a hand-in, merge or delivery that adds one is returned, and the next accepted revision makes the lists explicit"
	case KindUnimplemented:
		return fmt.Sprintf("part %s has no file", f.Part)
	case KindEmptiedPart:
		return fmt.Sprintf("part %s has no source file left: %s", f.Part, f.Reason)
	case KindUnusedDependency:
		return fmt.Sprintf("%s → %s is declared and no import uses it any more", f.Part, f.Uses)
	case KindUnverifiedAnchor:
		if f.Reason != "" {
			return fmt.Sprintf("source anchor %q is not checked: %s", f.File, f.Reason)
		}
		return fmt.Sprintf("source anchor %q names no file to check", f.File)
	case KindUnresolvedImport:
		if f.Import != "" {
			return fmt.Sprintf("%s:%d: import %q is undecided: %s", f.File, f.Line, f.Import, reasonText(f.Reason))
		}
		return fmt.Sprintf("%s: Marshal does not resolve %s yet", f.File, f.Reason)
	case KindMissingPath:
		return fmt.Sprintf("part %s declares path %q, which matches no file", f.Part, f.File)
	case KindExcludedSource:
		return fmt.Sprintf("%s (such as %s)", f.Reason, f.File)
	case KindSkippedSource:
		return fmt.Sprintf("%s under build, dist, third_party or dot directories (such as %s) not held to the ownership rule; uses of another part are still read where a part owns the file", f.Reason, f.File)
	}
	return f.Kind + " " + f.File
}

// reasonText says an import site's undecided reason in plain words.
func reasonText(reason string) string {
	switch reason {
	case ReasonMissingTarget:
		return "it names the project's own code, but no file is there"
	case ReasonUnresolvedAlias:
		return "a path alias or a top-level directory could supply it, and Marshal does not resolve it"
	case ReasonPossiblyInternal:
		return "another source root of the project could supply it"
	case ReasonWorkspaceUnbuilt:
		return "it names a workspace package whose entry file is not built in the tree"
	case ReasonPythonImportPath:
		return "the runtime Python import path does not identify one repository file"
	case ReasonPythonNamespace:
		return "the Python namespace package has no source file"
	case ReasonPythonPackageAttribute:
		return "the Python package may supply an attribute instead of loading the submodule"
	case ReasonDynamicImport:
		return "its name is computed at run time"
	case ReasonJSPackageMetadata:
		return "the package manifest is unavailable or invalid"
	case ReasonJSConfigUnavailable:
		return "the TypeScript project settings cannot be determined"
	case ReasonJSPackageUnavailable:
		return "the tree does not establish which installed package provides it"
	case ReasonJSNonRepositoryTarget:
		return "the specifier cannot be resolved to a file from this tree"
	case ReasonJSRequireResolvePaths:
		return "require.resolve has options that may change its search paths"
	case ReasonWorkspaceLinkUnverified:
		return "the tree does not establish a link to a workspace member"
	case ReasonPackageNotExported:
		return "the package does not export that subpath for this request"
	case ReasonModuleMismatch:
		return "a replace directive points it at a directory with no go.mod"
	case ReasonGoModuleUnavailable:
		return "a Go module or workspace manifest needed to resolve it is unavailable or invalid"
	case ReasonGoModuleUnselected:
		return "the Go build does not select a repository module that could supply it"
	case ReasonGoModuleAmbiguous:
		return "more than one selected Go module supplies it"
	case ReasonGoBuildUndecided:
		return "the files that can share the importing Go build cannot all be determined"
	}
	return reason
}

// Map answers which part owns a path.
type Map struct {
	contract projectcontext.Contract
	parent   map[string]string
	deps     map[string]map[string]bool
	// paths indexes the parts that declare each path, in declaration order.
	paths map[string][]string
	// stars indexes every direct-files selector ("dir/*", "*") of an active
	// part by its directory ("." for the repository root).
	stars map[string][]string
	// exact is set for a compiled contract, which is held to the exact
	// rules.
	exact bool
	ties  []Tie
}

// Tie is one path that two active parts both name. In a compiled contract
// it is refused when the contract is submitted.
type Tie struct {
	Path   string
	First  string
	Second string
}

func (t Tie) String() string {
	return fmt.Sprintf("path %q is listed by two parts, %q and %q", t.Path, t.First, t.Second)
}

func NewMap(c projectcontext.Contract) *Map {
	m := &Map{contract: c, parent: map[string]string{}, deps: map[string]map[string]bool{}, paths: map[string][]string{}, stars: map[string][]string{}, exact: c.Compiled != nil}
	for _, v := range c.Components {
		if v.Removed {
			continue
		}
		for _, q := range v.Paths {
			q = clean(q)
			index, key := m.paths, q
			if dir, selector := projectcontext.DirectFiles(q); m.exact && selector {
				index, key = m.stars, dir
			}
			owners := index[key]
			if slices.Contains(owners, v.ID) {
				continue
			}
			if m.exact && len(owners) > 0 {
				m.ties = append(m.ties, Tie{Path: q, First: owners[0], Second: v.ID})
				continue
			}
			index[key] = append(owners, v.ID)
		}
		m.parent[v.ID] = v.Parent
		m.deps[v.ID] = map[string]bool{}
		for _, d := range v.Dependencies {
			m.deps[v.ID][d] = true
		}
		// A planned dependency allows the use exactly as a dependency
		// does, so the work that builds it passes.
		for _, d := range v.PlannedDependencies {
			m.deps[v.ID][d] = true
		}
	}
	sort.Slice(m.ties, func(i, j int) bool {
		if m.ties[i].Path != m.ties[j].Path {
			return m.ties[i].Path < m.ties[j].Path
		}
		return m.ties[i].Second < m.ties[j].Second
	})
	return m
}

// Exact reports whether the contract is compiled and held to the exact
// rules.
func (m *Map) Exact() bool { return m.exact }

// Ties are the paths two active parts both name, in path order.
func (m *Map) Ties() []Tie { return m.ties }

// Owner is the part with the most specific path that contains p, or "". When
// several parts name that same path it is the first one declared; Owners
// has them all.
func (m *Map) Owner(p string) string {
	if owners, _ := m.owners(p); len(owners) > 0 {
		return owners[0]
	}
	return ""
}

// Owners are the parts with the most specific path that contains p, in the
// order the architecture declares them. In a legacy contract each part
// naming that path owns the file.
func (m *Map) Owners(p string) []string {
	owners, _ := m.owners(p)
	return append([]string(nil), owners...)
}

// owners returns the owners of the most specific match and its specificity
// (0 for the repository root), or nil and -1. Exact paths come first,
// followed by the directory's direct-files selector and then ancestors.
func (m *Map) owners(p string) ([]string, int) {
	x := clean(p)
	if x != "." && x != "/" && x != ".." {
		if ids := m.paths[x]; len(ids) > 0 {
			return ids, len(x)
		}
		if dir := path.Dir(x); len(m.stars[dir]) > 0 {
			return m.stars[dir], len(dir) + 1
		}
		x = path.Dir(x)
	}
	for ; x != "." && x != "/" && x != ".."; x = path.Dir(x) {
		if ids := m.paths[x]; len(ids) > 0 {
			return ids, len(x)
		}
	}
	if ids := m.paths[x]; len(ids) > 0 && x != "." {
		return ids, len(x)
	}
	if ids := m.paths["."]; len(ids) > 0 {
		return ids, 0
	}
	return nil, -1
}

// DeclaresDependencies reports whether any part declares a dependency.
func (m *Map) DeclaresDependencies() bool {
	for _, deps := range m.deps {
		if len(deps) > 0 {
			return true
		}
	}
	return false
}

// EnforcesDependencies reports whether dependency rules hold: the contract
// marks its allow-lists explicit (an empty list then means no edge at all),
// or, for a legacy contract, some part declares a dependency.
func (m *Map) EnforcesDependencies() bool {
	return m.exact || m.contract.ExplicitDependencies || m.DeclaresDependencies()
}

// Legacy reports whether the contract predates explicit allow-lists and
// declares no dependency, so its dependency rule is not in force.
func (m *Map) Legacy() bool { return !m.EnforcesDependencies() }

// importOwners own an import target; an extension-less module path also
// matches a part declared by its file name, and the most specific match
// wins. matched is the path that match was found for.
func (m *Map) importOwners(p string) (owners []string, matched string) {
	best, length := m.owners(p)
	matched = p
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".vue", ".svelte", ".py", ".go"} {
		if found, l := m.owners(p + ext); l > length {
			best, length, matched = found, l, p+ext
		}
	}
	return best, matched
}

// ancestors is id followed by the parts that contain it.
func (m *Map) ancestors(id string) []string {
	chain, seen := []string{}, map[string]bool{}
	for x := id; x != "" && !seen[x]; x = m.parent[x] {
		chain = append(chain, x)
		seen[x] = true
	}
	return chain
}

// Ancestors is id followed by the parts that contain it, innermost first.
func (m *Map) Ancestors(id string) []string { return m.ancestors(id) }

// Contains reports whether container is id or contains it.
func (m *Map) Contains(container, id string) bool {
	for _, x := range m.ancestors(id) {
		if x == container {
			return true
		}
	}
	return false
}

// Allowed reports whether part from may use part to: the same part, one
// inside the other, or a declared dependency. A compiled contract allows
// exactly the pair a dependency names; a legacy contract also lets a
// dependency declared by a part containing from, on a part containing to,
// stand for the parts inside them.
func (m *Map) Allowed(from, to string) bool {
	if from == to || m.Contains(from, to) || m.Contains(to, from) {
		return true
	}
	if m.exact {
		return m.deps[from][to]
	}
	for _, a := range m.ancestors(from) {
		for _, b := range m.ancestors(to) {
			if m.deps[a][b] {
				return true
			}
		}
	}
	return false
}

// Source reads a file's text at the checked commit; ok is false when it
// does not exist there (deleted, or not a file).
type Source func(path string) (text string, ok bool)

// GoModules maps each Go module path in the repository to the directory of
// its go.mod ("." for the root).
type GoModules map[string]string

// Equal reports whether two maps name the same modules in the same places.
func (g GoModules) Equal(o GoModules) bool {
	if len(g) != len(o) {
		return false
	}
	for module, dir := range g {
		if d, ok := o[module]; !ok || d != dir {
			return false
		}
	}
	return true
}

// encloses reports whether a go.mod of the map lies in file's directory or
// above it, so the file's imports are resolved by a module.
func (g GoModules) encloses(file string) bool {
	file = clean(file)
	for _, dir := range g {
		if dir = clean(dir); dir == "." || strings.HasPrefix(file, dir+"/") {
			return true
		}
	}
	return false
}

// resolve maps a Go import path to a repository path by the longest module
// path that prefixes it.
func (g GoModules) resolve(spec string) (string, bool) {
	best, dir, found := "", "", false
	for module, d := range g {
		if module == "" {
			continue
		}
		if (spec == module || strings.HasPrefix(spec, module+"/")) && len(module) > len(best) {
			best, dir, found = module, d, true
		}
	}
	if !found {
		return "", false
	}
	return clean(path.Join(dir, strings.TrimPrefix(strings.TrimPrefix(spec, best), "/"))), true
}

// Check compares changed files with the architecture. taskParts limits
// where a task may write (with the parts inside them); nil means no task.
// module is the Go module path from go.mod ("" when there is none). Every
// undeclared use is returned, whether or not the contract enforces
// dependencies; see CheckFiles for the undecided rules.
//
// A file that several parts name belongs to each of them: it is inside the
// task when one of them is, and code may use it when it may use one of
// them. So a test that loads a module to reach the one function it tests
// needs only the link to that function's part.
func Check(m *Map, files []string, taskParts []string, module string, read Source) []Finding {
	modules := GoModules{}
	if module != "" {
		modules[module] = "."
	}
	findings, _ := CheckFiles(m, files, taskParts, modules, read)
	return findings
}

// Resolution is what a check knows about how the repository names its own
// code beyond relative paths: every Go module, the tree's Python layout, and,
// for the whole-tree check, the repository's top-level directories, the
// packages directly under a src or lib directory, the path alias keys and
// base-URL names of every tsconfig or jsconfig, and the names of the tree's
// own package.json packages. Those last ones only mark imports Marshal does
// not resolve yet (unresolved_import); they never decide a use.
type Resolution struct {
	Modules GoModules
	// Roots are top-level directory names ("src", "packages").
	Roots map[string]bool
	// PythonRoots are packages or modules directly under src/ or lib/.
	PythonRoots map[string]bool
	// Snapshot is the tree the files are checked in. With it, and a
	// compiled contract, the files are held to the exact rules: an import
	// is charged to the owner of a file that exists in the snapshot.
	Snapshot *Snapshot
	// Configs are the path settings of each tsconfig or jsconfig file.
	Configs []PathConfig
	// Packages are the names of the tree's own package.json packages
	// ("@acme/ui"), which its other packages may import by name.
	Packages map[string]bool
	// Python is which Python modules and packages the tree holds. nil when
	// the caller has no listing of the tree: every absolute import then
	// resolves as a path from the repository root.
	Python *PythonLayout
}

// PathConfig is what one tsconfig or jsconfig says about the files under
// its directory: its path alias keys ("@/*") and, with a baseUrl, the names
// directly under the base that a bare specifier may start with.
type PathConfig struct {
	Dir       string
	Aliases   []string
	BaseNames map[string]bool
}

// PythonLayout is the Python code a tree holds, so an absolute import is
// counted as a use of a part only when it names the project's own module,
// never a standard-library or installed one that shares a directory's name.
type PythonLayout struct {
	// modules are "a/b" for a/b.py and for a/b/__init__.py.
	modules map[string]bool
	// dirs are directories with Python source somewhere below them.
	dirs map[string]bool
	// nested are the trailing paths, two segments or more, of every module
	// and directory below the root: "app/b/y" for backend/app/b/y.py, which
	// an import resolves when backend is on the import path.
	nested map[string]bool
}

// NewPythonLayout reads the Python layout of a tree's tracked files.
func NewPythonLayout(files []string) *PythonLayout {
	l := &PythonLayout{modules: map[string]bool{}, dirs: map[string]bool{}, nested: map[string]bool{}}
	addNested := func(p string) {
		parts := strings.Split(p, "/")
		for i := 1; i+2 <= len(parts); i++ {
			l.nested[strings.Join(parts[i:], "/")] = true
		}
	}
	for _, f := range files {
		f = clean(f)
		if !strings.HasSuffix(strings.ToLower(f), ".py") || strings.HasPrefix(f, ".marshal/") {
			continue
		}
		module := f[:len(f)-len(".py")]
		if path.Base(module) == "__init__" {
			module = path.Dir(module)
		}
		if !l.modules[module] {
			l.modules[module] = true
			addNested(module)
		}
		for d := path.Dir(f); d != "." && d != "/" && !l.dirs[d]; d = path.Dir(d) {
			l.dirs[d] = true
			addNested(d)
		}
	}
	return l
}

type pythonTarget int

const (
	pythonExternal  pythonTarget = iota // not the project's code: ignored
	pythonUse                           // a module or package of the tree
	pythonUndecided                     // may be the project's code: unresolved
)

// classify decides an absolute import target. A target is a use when the
// tree holds it as a module (a.py) or a regular package (a/__init__.py),
// which an import from the repository root finds before any installed
// module, or as a folder of Python source two levels deep or more
// (internal/api), a namespace package no installed top-level module shares.
// A top-level folder that only holds Python source is a namespace package
// that a standard-library or installed module of the same name shadows
// ("import platform"), and a module found only below a sub-directory needs
// that sub-directory on the import path: both are undecided. Anything else
// is not the project's code.
func (l *PythonLayout) classify(target string, res Resolution) pythonTarget {
	nested := strings.Contains(target, "/")
	switch {
	case l.modules[target], nested && l.dirs[target]:
		return pythonUse
	case l.dirs[target], nested && l.nested[target]:
		return pythonUndecided
	}
	if first, _, _ := strings.Cut(target, "/"); res.PythonRoots[first] && !res.Roots[first] {
		return pythonUndecided
	}
	return pythonExternal
}

// CheckFiles is Check with every Go module of the repository, and it also
// returns the rules it could not decide: a file it could not read or parse,
// Go source no module resolves, and source in a language whose imports it
// does not read.
func CheckFiles(m *Map, files []string, taskParts []string, modules GoModules, read Source) (findings, unknowns []Finding) {
	return CheckFilesIn(m, files, taskParts, Resolution{Modules: modules}, read)
}

// CheckFilesIn is CheckFiles under a full Resolution: an import that may
// name the project's own code through an alias, a base URL, a workspace
// package or a Python package below the root, and that Marshal does not
// resolve yet, is also undecided.
func CheckFilesIn(m *Map, files []string, taskParts []string, res Resolution, read Source) (findings, unknowns []Finding) {
	if m.exact && res.Snapshot != nil {
		return checkFilesExact(m, files, taskParts, res.Snapshot, read)
	}
	modules := res.Modules
	inTask := func(owners []string) bool {
		for _, owner := range owners {
			for _, p := range taskParts {
				if m.Contains(p, owner) {
					return true
				}
			}
		}
		return false
	}
	mayUse := func(owners, used []string) bool {
		for _, from := range owners {
			for _, to := range used {
				if m.Allowed(from, to) {
					return true
				}
			}
		}
		return false
	}
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	for _, f := range sorted {
		f = clean(f)
		owners := m.Owners(f)
		if len(owners) == 0 {
			findings = append(findings, Finding{Kind: KindUnowned, File: f})
			continue
		}
		owner := owners[0]
		if taskParts != nil && !inTask(owners) {
			findings = append(findings, Finding{Kind: KindOutsideTask, File: f, Part: owner, TaskParts: strings.Join(taskParts, ", ")})
		}
		language, adapter := Language(f)
		if language == "" {
			continue
		}
		if !adapter {
			unknowns = append(unknowns, Finding{Kind: KindNoAdapter, File: f, Part: owner, Reason: language})
			continue
		}
		text, ok := read(f)
		if !ok {
			continue // deleted at the checked commit
		}
		targets, problem, jsSpecs := readImports(f, text, modules)
		if problem != nil {
			unknowns = append(unknowns, *problem)
		}
		var unresolved []string
		if res.Python != nil && strings.EqualFold(path.Ext(f), ".py") {
			kept := targets[:0:0]
			for _, t := range targets {
				if strings.HasPrefix(t.spec, ".") {
					kept = append(kept, t)
					continue
				}
				switch res.Python.classify(t.path, res) {
				case pythonUse:
					kept = append(kept, t)
				case pythonUndecided:
					unresolved = append(unresolved, t.spec)
				}
			}
			targets = kept
		}
		unresolved = append(unresolved, unresolvedImports(f, jsSpecs, targets, res, m)...)
		if len(unresolved) > 0 {
			reason := fmt.Sprintf("%d import(s) such as %q (a path alias, base URL, workspace package or Python package below the repository root)", len(unresolved), unresolved[0])
			unknowns = append(unknowns, Finding{Kind: KindUnresolvedImport, File: f, Part: owner, Reason: reason})
		}
		seen := map[string]bool{}
		for _, target := range targets {
			used, matched := m.importOwners(target.path)
			if len(used) == 0 || seen[used[0]] || mayUse(owners, used) {
				continue
			}
			seen[used[0]] = true
			finding := Finding{Kind: KindUndeclaredDependency, File: f, Part: owner, Uses: used[0], Import: strings.Clone(target.spec)}
			if len(used) > 1 {
				finding.Shared, finding.Target = append([]string(nil), used...), matched
			}
			findings = append(findings, finding)
		}
	}
	return findings, unknowns
}

type importTarget struct{ spec, path string }

// jsGuessedImport recognizes relative import syntax exposed by unmasking
// a guessed literal. jsScanSites reads the actual imports.
var jsGuessedImport = regexp.MustCompile(`(?m)\b(?:import|export)\s[^'"` + "`" + `;()]*?\bfrom\s*['"]([^'"\n]*)['"]|\bimport\s*\(\s*['"]([^'"\n]*)['"]\s*\)|\brequire\s*\(\s*['"]([^'"\n]*)['"]\s*\)|(?:^|[;{}])\s*import\s*['"]([^'"\n]*)['"]`)

// jsImports reads literal specifiers and reports a relative import that
// the legacy masking may have hidden in a guessed span.
func jsImports(file, text string) (specs []string, ok bool, hidden string) {
	var masked string
	var guessed [][2]int
	if ext := strings.ToLower(path.Ext(file)); ext == ".vue" || ext == ".svelte" {
		masked, ok, guessed = maskScriptsRegions(text, true, true)
	} else {
		masked, ok, guessed = maskJSRegions(text, false, true, true)
	}
	jsScanSites(file, text, masked, func(site Import, _ jsSiteMode, _ string) {
		if site.Unknown == "" {
			specs = append(specs, site.Spec)
		}
	})
	return specs, ok, hiddenJSImport(text, masked, guessed)
}

// hiddenJSImport reports a relative import that is only visible when a
// guessed literal is restored. It cannot be counted as a proven import.
func hiddenJSImport(text, masked string, guessed [][2]int) string {
	if len(guessed) == 0 {
		return ""
	}
	found := map[int]bool{}
	for _, m := range jsGuessedImport.FindAllStringSubmatchIndex(masked, -1) {
		for g := 1; g <= 4; g++ {
			if m[2*g] >= 0 {
				found[m[2*g]] = true
			}
		}
	}
	alt := []byte(masked)
	for _, s := range guessed {
		copy(alt[s[0]:s[1]], text[s[0]:s[1]])
	}
	for _, m := range jsGuessedImport.FindAllStringSubmatchIndex(string(alt), -1) {
		for g := 1; g <= 4; g++ {
			at := m[2*g]
			if at < 0 || found[at] {
				continue
			}
			spec := text[at:m[2*g+1]]
			if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
				continue
			}
			for _, s := range guessed {
				if m[0] < s[1] && s[0] < m[1] {
					return strings.Clone(spec)
				}
			}
		}
	}
	return ""
}

// unresolvedImports are the JavaScript or TypeScript imports of file that
// may name the project's own code but that Marshal does not resolve yet: a
// specifier matching a path alias or a base-URL name of a config above the
// file, naming one of the tree's own packages, or starting with a top-level
// directory. Without a Python layout, a Python absolute import of a package
// under src/ or lib/ that the repository root does not resolve is one too.
// It is a heuristic until real resolvers read tsconfig, workspaces and Python
// packaging, so it only marks the file undecided.
func unresolvedImports(file string, jsSpecs []string, targets []importTarget, res Resolution, m *Map) []string {
	var out []string
	switch strings.ToLower(path.Ext(file)) {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		for _, spec := range jsSpecs {
			if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") {
				continue
			}
			if jsUnresolved(file, spec, res) {
				out = append(out, spec)
			}
		}
	case ".py":
		if res.Python != nil {
			return nil // decided by the layout
		}
		for _, t := range targets {
			if strings.HasPrefix(t.spec, ".") {
				continue
			}
			if owners, _ := m.importOwners(t.path); len(owners) > 0 {
				continue
			}
			first, _, _ := strings.Cut(t.spec, ".")
			if res.PythonRoots[first] && !res.Roots[first] {
				out = append(out, t.spec)
			}
		}
	}
	return out
}

// jsUnresolved reports whether a bare specifier may name the project's own
// code; see unresolvedImports.
func jsUnresolved(file, spec string, res Resolution) bool {
	first, rest, nested := strings.Cut(spec, "/")
	if nested && res.Roots[first] {
		return true
	}
	name := first
	if strings.HasPrefix(spec, "@") && nested {
		scoped, _, _ := strings.Cut(rest, "/")
		name = first + "/" + scoped
	}
	if res.Packages[name] {
		return true
	}
	file = clean(file)
	for _, c := range res.Configs {
		if c.Dir != "." && !strings.HasPrefix(file, c.Dir+"/") {
			continue
		}
		for _, alias := range c.Aliases {
			if prefix, wild := strings.CutSuffix(alias, "*"); wild && prefix != "" && strings.HasPrefix(spec, prefix) || !wild && spec == alias {
				return true
			}
		}
		if c.BaseNames[first] {
			return true
		}
	}
	return false
}

var pyIdent = regexp.MustCompile(`^[A-Za-z_]\w*$`)

// imports are the repository paths a file uses, by language. Only imports
// that name repository paths count: the repository's own Go modules,
// relative paths for JavaScript and TypeScript, and dotted module paths for
// Python (resolved as directories from the repository root or relatively).
// problem is set when the imports could not all be read.
func imports(file, text string, modules GoModules) (out []importTarget, problem *Finding) {
	out, problem, _ = readImports(file, text, modules)
	return out, problem
}

// readImports is imports that also returns every JavaScript-family
// specifier, relative or not, for unresolvedImports.
func readImports(file, text string, modules GoModules) (out []importTarget, problem *Finding, jsSpecs []string) {
	dir := path.Dir(file)
	switch ext := strings.ToLower(path.Ext(file)); ext {
	case ".go":
		if !modules.encloses(file) {
			return nil, &Finding{Kind: KindNoGoModule, File: file}, nil
		}
		specs, ok := goImports(file, text)
		if !ok {
			problem = &Finding{Kind: KindUnparsed, File: file, Reason: "the Go import section does not parse"}
		}
		for _, s := range specs {
			if p, ok := modules.resolve(s); ok {
				out = append(out, importTarget{s, p})
			}
		}
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		specs, ok, hidden := jsImports(file, text)
		switch {
		case !ok:
			problem = &Finding{Kind: KindUnparsed, File: file, Reason: "a comment or template literal never ends"}
		case hidden != "":
			problem = &Finding{Kind: KindUnparsed, File: file, Reason: fmt.Sprintf("the import %q may be hidden by text read as a regular expression or a string", hidden)}
		}
		jsSpecs = specs
		for _, spec := range specs {
			if jsRelative(spec) {
				out = append(out, importTarget{spec, clean(path.Join(dir, spec))})
			}
		}
	case ".py":
		text, problem = pySourceText(file, text)
		if problem != nil {
			return nil, problem, nil
		}
		_, statements, why := pyParseImports(text)
		if why != "" {
			return nil, &Finding{Kind: KindUnparsed, File: file, Reason: why}, nil
		}
		for _, stmt := range statements {
			if !stmt.from {
				continue
			}
			base := ""
			if stmt.level > 0 {
				base = dir
				for i := 1; i < stmt.level; i++ {
					base = path.Dir(base)
				}
			}
			dots := strings.Repeat(".", stmt.level)
			module := clean(path.Join(base, strings.ReplaceAll(stmt.module, ".", "/")))
			out = append(out, importTarget{dots + stmt.module, module})
			prefix := dots + stmt.module
			if stmt.module != "" {
				prefix += "."
			}
			for _, name := range stmt.names {
				if name.name != "*" {
					out = append(out, importTarget{prefix + name.name, clean(path.Join(module, name.name))})
				}
			}
		}
		for _, stmt := range statements {
			if !stmt.from {
				for _, name := range stmt.names {
					out = append(out, importTarget{name.name, strings.ReplaceAll(name.name, ".", "/")})
				}
			}
		}
	}
	return out, problem, jsSpecs
}

func clean(p string) string {
	return path.Clean(p)
}
