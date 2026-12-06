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
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Finding kinds. A failed rule makes a check DRIFTED; an undecided one
// (an unknown) makes it PARTIAL.
const (
	KindUnowned              = "unowned"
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
	// Constraint is the build constraint of the importing file, when the
	// use exists only in some builds.
	Constraint string `json:"constraint,omitempty"`
}

func (f Finding) String() string {
	switch f.Kind {
	case KindUnowned:
		return fmt.Sprintf("%s belongs to no part of the architecture", f.File)
	case KindOutsideTask:
		return fmt.Sprintf("%s belongs to part %s, outside this task's parts (%s)", f.File, f.Part, f.TaskParts)
	case KindUndeclaredDependency:
		only := ""
		if f.Constraint != "" {
			only = " (only in builds with " + f.Constraint + ")"
		}
		return fmt.Sprintf("%s in part %s uses part %s (%s), but the architecture declares no %s → %s dependency%s", f.File, f.Part, f.Uses, f.Import, f.Part, f.Uses, only)
	case KindMissingAnchor:
		return fmt.Sprintf("source anchor %q does not resolve: %s", f.File, f.Reason)
	case KindUnparsed:
		return fmt.Sprintf("%s: imports could not be read: %s", f.File, f.Reason)
	case KindUnread:
		return fmt.Sprintf("%s could not be read: %s", f.File, f.Reason)
	case KindNoAdapter:
		return fmt.Sprintf("%s: Marshal does not read %s imports yet", f.File, f.Reason)
	case KindNoGoModule:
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
	case ReasonDynamicImport:
		return "its name is computed at run time"
	case ReasonModuleMismatch:
		return "a replace directive points it at a directory with no go.mod that declares that module"
	}
	return reason
}

// Map answers which part owns a path.
type Map struct {
	contract projectcontext.Contract
	parent   map[string]string
	deps     map[string]map[string]bool
	// paths indexes every declared path of an active part to its owner, so
	// Owner walks a file's directories instead of scanning every part.
	paths map[string]string
	// stars indexes every direct-files selector ("dir/*", "*") of an active
	// part by its directory ("." for the repository root).
	stars map[string]string
	// exact is set for a compiled contract, which is held to the exact
	// rules.
	exact bool
	ties  []Tie
}

// Tie is one path that two active parts both name. In a compiled contract
// it is refused when the contract is submitted; a legacy contract keeps the
// rule it was accepted under, where the first part to name the path owns it.
type Tie struct {
	Path   string
	First  string
	Second string
}

func (t Tie) String() string {
	return fmt.Sprintf("path %q is listed by two parts, %q and %q", t.Path, t.First, t.Second)
}

func NewMap(c projectcontext.Contract) *Map {
	m := &Map{contract: c, parent: map[string]string{}, deps: map[string]map[string]bool{}, paths: map[string]string{}, stars: map[string]string{}, exact: c.Compiled != nil}
	for _, v := range c.Components {
		if v.Removed {
			continue
		}
		for _, q := range v.Paths {
			q = clean(q)
			index, key := m.paths, q
			if dir, selector := projectcontext.DirectFiles(q); selector {
				index, key = m.stars, dir
			}
			// The first part to declare a path keeps it.
			switch first := index[key]; {
			case first == "":
				index[key] = v.ID
			case first != v.ID:
				m.ties = append(m.ties, Tie{Path: q, First: first, Second: v.ID})
			}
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

// Owner is the part with the most specific path that contains p, or "".
func (m *Map) Owner(p string) string {
	owner, _ := m.owner(p)
	return owner
}

// owner is the owner of p and how specific the match was (0 for the
// repository root "."), or "" and -1. The most specific declared path wins:
// p itself, then the direct-files selector of p's directory, then p's
// directories up to the root.
func (m *Map) owner(p string) (string, int) {
	x := clean(p)
	if id := m.paths[x]; id != "" {
		if x == "." {
			return id, 0
		}
		return id, len(x)
	}
	if len(m.stars) > 0 && x != "." && x != "/" && x != ".." {
		if dir := path.Dir(x); m.stars[dir] != "" {
			return m.stars[dir], len(dir) + 1
		}
	}
	for x != "." && x != "/" && x != ".." {
		x = path.Dir(x)
		if id := m.paths[x]; id != "" {
			if x == "." {
				return id, 0
			}
			return id, len(x)
		}
	}
	if id := m.paths["."]; id != "" {
		return id, 0
	}
	return "", -1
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

// importOwner owns an import target; an extension-less module path also
// matches a part declared by its file name, and the most specific match wins.
func (m *Map) importOwner(p string) string {
	best, length := m.owner(p)
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".vue", ".svelte", ".py", ".go"} {
		if owner, l := m.owner(p + ext); l > length {
			best, length = owner, l
		}
	}
	return best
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
func Check(m *Map, files []string, taskParts []string, module string, read Source) []Finding {
	modules := GoModules{}
	if module != "" {
		modules[module] = "."
	}
	findings, _ := CheckFiles(m, files, taskParts, modules, read)
	return findings
}

// Resolution is what a check knows about how the repository names its own
// code beyond relative paths: every Go module, and, for the whole-tree
// check, the repository's top-level directories, the packages directly
// under a src or lib directory, and the path alias keys of a root
// tsconfig.json or jsconfig.json. The last three only mark imports Marshal
// does not resolve yet (unresolved_import); they never decide a use.
type Resolution struct {
	Modules GoModules
	// Roots are top-level directory names ("src", "packages").
	Roots map[string]bool
	// PythonRoots are packages or modules directly under src/ or lib/.
	PythonRoots map[string]bool
	// Aliases are path alias keys such as "@/*" or "~lib".
	Aliases []string
	// Snapshot is the tree the files are checked in. With it, and a
	// compiled contract, the files are held to the exact rules: an import
	// is charged to the owner of a file that exists in the snapshot.
	Snapshot *Snapshot
}

// CheckFiles is Check with every Go module of the repository, and it also
// returns the rules it could not decide: a file it could not read or parse,
// Go source no module resolves, and source in a language whose imports it
// does not read.
func CheckFiles(m *Map, files []string, taskParts []string, modules GoModules, read Source) (findings, unknowns []Finding) {
	return CheckFilesIn(m, files, taskParts, Resolution{Modules: modules}, read)
}

// CheckFilesIn is CheckFiles under a full Resolution: an import that may
// name the project's own code through an alias, a base URL or a src layout,
// and that Marshal does not resolve yet, is also undecided.
func CheckFilesIn(m *Map, files []string, taskParts []string, res Resolution, read Source) (findings, unknowns []Finding) {
	if m.exact && res.Snapshot != nil {
		return checkFilesExact(m, files, taskParts, res.Snapshot, read)
	}
	modules := res.Modules
	allowed := func(owner string) bool {
		for _, p := range taskParts {
			if m.Contains(p, owner) {
				return true
			}
		}
		return false
	}
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	for _, f := range sorted {
		f = clean(f)
		owner := m.Owner(f)
		if owner == "" {
			findings = append(findings, Finding{Kind: KindUnowned, File: f})
			continue
		}
		if taskParts != nil && !allowed(owner) {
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
		targets, problem := imports(f, text, modules)
		if problem != nil {
			unknowns = append(unknowns, *problem)
		}
		seen := map[string]bool{}
		unresolved := unresolvedImports(f, text, targets, res, m)
		if len(unresolved) > 0 {
			reason := fmt.Sprintf("%d import(s) such as %q (a path alias, base URL or src layout)", len(unresolved), unresolved[0])
			unknowns = append(unknowns, Finding{Kind: KindUnresolvedImport, File: f, Part: owner, Reason: reason})
		}
		for _, target := range targets {
			used := m.importOwner(target.path)
			if used == "" || seen[used] || m.Allowed(owner, used) {
				continue
			}
			seen[used] = true
			findings = append(findings, Finding{Kind: KindUndeclaredDependency, File: f, Part: owner, Uses: used, Import: target.spec})
		}
	}
	return findings, unknowns
}

type importTarget struct{ spec, path string }

// jsSpecifiers are every import specifier of a JavaScript-family file,
// relative or not, read the same way imports reads them.
func jsSpecifiers(file, text string) []string {
	ext := strings.ToLower(path.Ext(file))
	masked := ""
	if ext == ".vue" || ext == ".svelte" {
		masked, _ = maskScripts(text)
	} else {
		masked, _ = maskJS(text)
	}
	var out []string
	for _, m := range jsImport.FindAllStringSubmatchIndex(masked, -1) {
		for g := 1; g <= 4; g++ {
			if m[2*g] >= 0 {
				out = append(out, text[m[2*g]:m[2*g+1]])
			}
		}
	}
	return out
}

// unresolvedImports are the imports of file that may name the project's own
// code but that Marshal does not resolve yet: a JavaScript or TypeScript
// specifier matching a path alias or starting with a top-level directory,
// and a Python absolute import of a package under src/ or lib/ that the
// repository root does not resolve. It is a heuristic until real resolvers
// read tsconfig and Python packaging, so it only marks the file undecided.
func unresolvedImports(file, text string, targets []importTarget, res Resolution, m *Map) []string {
	if len(res.Roots) == 0 && len(res.PythonRoots) == 0 && len(res.Aliases) == 0 {
		return nil
	}
	var out []string
	switch strings.ToLower(path.Ext(file)) {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		for _, spec := range jsSpecifiers(file, text) {
			if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") {
				continue
			}
			matched := false
			for _, alias := range res.Aliases {
				if prefix, wild := strings.CutSuffix(alias, "*"); wild && prefix != "" && strings.HasPrefix(spec, prefix) || !wild && spec == alias {
					matched = true
					break
				}
			}
			if first, _, nested := strings.Cut(spec, "/"); matched || nested && res.Roots[first] {
				out = append(out, spec)
			}
		}
	case ".py":
		for _, t := range targets {
			if strings.HasPrefix(t.spec, ".") || m.importOwner(t.path) != "" {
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

var (
	jsImport = regexp.MustCompile(`(?m)\b(?:import|export)\s[^'"` + "`" + `;()]*?\bfrom\s*['"]([^'"\n]*)['"]|\bimport\s*\(\s*['"]([^'"\n]*)['"]\s*\)|\brequire\s*\(\s*['"]([^'"\n]*)['"]\s*\)|(?:^|[;{}])\s*import\s*['"]([^'"\n]*)['"]`)
	pyFrom   = regexp.MustCompile(`(?m)(?:^|[;:])[ \t]*from\s+(\.*)([A-Za-z_][\w.]*)?\s+import\b[ \t]*(\([^)]*\)|[^\n;]*)`)
	pyImport = regexp.MustCompile(`(?m)(?:^|[;:])[ \t]*import[ \t]+([^\n;]+)`)
	pyName   = regexp.MustCompile(`^[A-Za-z_][\w.]*$`)
	pyIdent  = regexp.MustCompile(`^[A-Za-z_]\w*$`)
)

// imports are the repository paths a file uses, by language. Only imports
// that name repository paths count: the repository's own Go modules,
// relative paths for JavaScript and TypeScript, and dotted module paths for
// Python (resolved as directories from the repository root or relatively).
// problem is set when the imports could not all be read.
func imports(file, text string, modules GoModules) (out []importTarget, problem *Finding) {
	dir := path.Dir(file)
	switch ext := strings.ToLower(path.Ext(file)); ext {
	case ".go":
		if !modules.encloses(file) {
			return nil, &Finding{Kind: KindNoGoModule, File: file}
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
		masked, ok := "", true
		if ext == ".vue" || ext == ".svelte" {
			masked, ok = maskScripts(text)
		} else {
			masked, ok = maskJS(text)
		}
		if !ok {
			problem = &Finding{Kind: KindUnparsed, File: file, Reason: "a comment or template literal never ends"}
		}
		for _, m := range jsImport.FindAllStringSubmatchIndex(masked, -1) {
			spec := ""
			for g := 1; g <= 4; g++ {
				if m[2*g] >= 0 {
					spec = text[m[2*g]:m[2*g+1]]
				}
			}
			if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
				out = append(out, importTarget{spec, clean(path.Join(dir, spec))})
			}
		}
	case ".py":
		masked, ok := maskPython(text)
		if !ok {
			problem = &Finding{Kind: KindUnparsed, File: file, Reason: "a triple-quoted string never ends"}
		}
		for _, m := range pyFrom.FindAllStringSubmatch(masked, -1) {
			dots, name := m[1], m[2]
			base := ""
			if dots != "" {
				base = dir
				for i := 1; i < len(dots); i++ {
					base = path.Dir(base)
				}
			}
			module := clean(path.Join(base, strings.ReplaceAll(name, ".", "/")))
			out = append(out, importTarget{dots + name, module})
			// "from . import store" names a module, not a symbol: each
			// imported name is also a candidate submodule of the package. A
			// name that is a symbol resolves to the package's own owner.
			for _, imported := range strings.Split(strings.Trim(strings.TrimSpace(m[3]), "()"), ",") {
				imported = strings.TrimSpace(imported)
				if i := strings.IndexAny(imported, " \t\n"); i >= 0 {
					imported = imported[:i] // "a as b"
				}
				if pyIdent.MatchString(imported) {
					spec := dots + imported
					if name != "" {
						spec = dots + name + "." + imported
					}
					out = append(out, importTarget{spec, clean(path.Join(module, imported))})
				}
			}
		}
		for _, m := range pyImport.FindAllStringSubmatch(masked, -1) {
			for _, name := range strings.Split(m[1], ",") {
				name = strings.TrimSpace(name)
				if i := strings.IndexAny(name, " \t"); i >= 0 {
					name = name[:i] // "a.b as c"
				}
				if pyName.MatchString(name) {
					out = append(out, importTarget{name, strings.ReplaceAll(name, ".", "/")})
				}
			}
		}
	}
	return out, problem
}

func clean(p string) string {
	p = path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "./"))
	return strings.TrimSuffix(p, "/")
}
