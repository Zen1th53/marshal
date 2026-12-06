package archconform

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Status is how a whole tree compares with the accepted architecture.
type Status string

const (
	// Verified: every rule passed with complete evidence for the tree.
	Verified Status = "VERIFIED"
	// Partial: no rule failed, but at least one could not be decided.
	Partial Status = "PARTIAL"
	// Drifted: at least one rule failed.
	Drifted Status = "DRIFTED"
	// Pending: the tree has not been checked yet.
	Pending Status = "PENDING"
	// Unchecked: checking is off, or there is no accepted architecture.
	Unchecked Status = "UNCHECKED"
)

// SkippedDirs are directory names whose files are never held to the
// ownership rule: vendored, generated, build and fixture trees. Directories
// whose name starts with "." are skipped too.
var SkippedDirs = []string{"vendor", "node_modules", "third_party", "dist", "build", "testdata", "__pycache__"}

// NonSourceDirs are the skipped directories that never hold the project's
// own code: vendored and installed dependencies, caches and test fixtures.
// The other skipped names (build, dist, third_party, dot-directories) can
// hold real code, such as a Go package named build, so source there is
// counted (SkippedSource) and its imports are still read where a part owns
// it.
var NonSourceDirs = []string{"vendor", "node_modules", "testdata", "__pycache__"}

// SkippedSource reports whether p is source in a known language that the
// ownership rule skips only for a build, dist, third_party or dot-directory
// in its path, outside every non-source directory.
func SkippedSource(p string) bool {
	p = clean(p)
	if language, _ := Language(p); language == "" || InScope(p) || strings.HasPrefix(p, ".marshal/") {
		return false
	}
	dirs := strings.Split(p, "/")
	for _, d := range dirs[:len(dirs)-1] {
		for _, n := range NonSourceDirs {
			if d == n {
				return false
			}
		}
	}
	return true
}

// ReadsImports reports whether the checks read the imports of p: source in
// a language Marshal reads, in scope or skipped only by a directory name
// that can hold real code (see SkippedSource).
func ReadsImports(p string) bool {
	_, adapter := Language(p)
	return adapter && (InScope(p) || SkippedSource(p))
}

var adapterLanguages = map[string]string{
	".go": "Go",
	".js": "JavaScript", ".jsx": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript",
	".ts": "TypeScript", ".tsx": "TypeScript", ".mts": "TypeScript", ".cts": "TypeScript",
	".vue": "Vue", ".svelte": "Svelte", ".py": "Python",
}

// Source languages Marshal holds to the ownership rule but whose imports it
// does not read yet.
var otherLanguages = map[string]string{
	".rs": "Rust", ".java": "Java", ".kt": "Kotlin", ".kts": "Kotlin", ".scala": "Scala", ".groovy": "Groovy",
	".c": "C", ".h": "C", ".cc": "C++", ".cpp": "C++", ".cxx": "C++", ".hpp": "C++", ".hh": "C++", ".hxx": "C++",
	".m": "Objective-C", ".mm": "Objective-C", ".cs": "C#", ".fs": "F#", ".swift": "Swift", ".dart": "Dart",
	".rb": "Ruby", ".php": "PHP", ".ex": "Elixir", ".exs": "Elixir", ".erl": "Erlang", ".hs": "Haskell",
	".clj": "Clojure", ".lua": "Lua", ".zig": "Zig", ".jl": "Julia", ".r": "R", ".pl": "Perl", ".pm": "Perl",
}

// Language names a source file's language; adapter reports whether Marshal
// reads its imports. language is "" for a file that is not source code.
func Language(p string) (language string, adapter bool) {
	ext := strings.ToLower(path.Ext(p))
	if l, ok := adapterLanguages[ext]; ok {
		return l, true
	}
	return otherLanguages[ext], false
}

// InScope reports whether a repository path is source code held to the
// ownership rule: every such file must belong to exactly one part.
func InScope(p string) bool {
	p = clean(p)
	if language, _ := Language(p); language == "" {
		return false
	}
	dirs := strings.Split(p, "/")
	for _, d := range dirs[:len(dirs)-1] {
		if strings.HasPrefix(d, ".") || SkippedDir(d) {
			return false
		}
	}
	return true
}

// SkippedDir reports whether a directory name is one of SkippedDirs.
func SkippedDir(name string) bool {
	for _, d := range SkippedDirs {
		if d == name {
			return true
		}
	}
	return false
}

// Tree is one commit's files and a reader for their text.
type Tree struct {
	Commit string
	// Files are every tracked file path.
	Files []string
	// Read returns the text of the given paths. A path missing from the
	// result could not be read (too large, or not a file) and is reported
	// as unknown, never skipped.
	Read func(paths []string) (map[string]string, error)
	// ReadImports optionally visits source text for import extraction. It
	// calls visit before reading the next file, in the supplied order.
	// Files over the import limit and other unread files have a reason.
	// Missing paths are omitted. The caller retains only extracted facts.
	ReadImports func(paths []string, visit func(path, text, unread string)) error
	// Entries are the same paths with their Git mode and object ID. When
	// set, Files may be left empty. They let the exact check read through a
	// symbolic link, name a submodule, and identify the snapshot.
	Entries []TreeEntry
	// Unread says why Read left a path out ("larger than 512 KiB"), or "".
	// It is optional.
	Unread func(path string) string
}

func (t Tree) visitImports(paths []string, visit func(path, text, unread string)) error {
	if len(paths) == 0 {
		return nil
	}
	if t.ReadImports != nil {
		return t.ReadImports(paths, visit)
	}
	texts, err := t.Read(paths)
	if err != nil {
		return err
	}
	for _, f := range paths {
		if text, ok := texts[f]; ok {
			visit(f, text, "")
		} else if t.Unread != nil {
			if why := t.Unread(f); why != "" {
				visit(f, "", why)
			}
		}
	}
	return nil
}

// ReadChunk is how many paths the architecture engine asks for at a time.
const ReadChunk = 512

// LanguageCount is how many in-scope files of one language were seen and how
// many of them had their imports read.
type LanguageCount struct {
	Files   int  `json:"files"`
	Checked int  `json:"checked"`
	Adapter bool `json:"adapter"`
}

// Report is a whole-tree check. Findings are failed rules and Unknown are
// rules that could not be decided; neither is ever cut.
type Report struct {
	Status   Status    `json:"status"`
	Reason   string    `json:"reason,omitempty"`
	Commit   string    `json:"commit,omitempty"`
	Contract string    `json:"contract,omitempty"`
	Files    int       `json:"files"`
	InScope  int       `json:"in_scope"`
	Checked  int       `json:"checked"`
	Findings []Finding `json:"findings"`
	Unknown  []Finding `json:"unknown"`
	// Edges are undeclared uses of another part. They are failures when the
	// contract enforces dependencies and unknowns for a legacy contract.
	Edges              []Finding                `json:"-"`
	UnknownCounts      map[string]int           `json:"unknown_counts"`
	Languages          map[string]LanguageCount `json:"languages"`
	UnimplementedParts []string                 `json:"unimplemented_parts"`
	// UnownedOther counts files outside the ownership scope (documentation,
	// configuration, assets) that belong to no part. They are not failures.
	UnownedOther       int      `json:"unowned_other"`
	UnownedOtherSample []string `json:"unowned_other_sample,omitempty"`
	// Legacy is set when the contract carries no compiled mark: the tree
	// was checked under the rules the contract was accepted with.
	Legacy bool `json:"legacy,omitempty"`
	// Snapshot is the digest of the checked tree (exact check only).
	Snapshot string `json:"snapshot,omitempty"`
	// Notes are remarks that hold nothing, such as a file the language's
	// own toolchain ignores and Marshal could not parse.
	Notes []Finding `json:"notes,omitempty"`
	// Grouping says how coarse the contract's grouping is (exact check
	// only).
	Grouping *Grouping `json:"grouping,omitempty"`
	// Sync are accepted statements the code no longer needs, such as a
	// dependency no import uses (exact check only). They are not failures
	// and not unknowns: they never change the status and block nothing.
	// The next revision drops them.
	Sync []Finding `json:"sync,omitempty"`
	// SkippedSource counts source files excluded by the compiled scope
	// with a reason in Notes. For legacy scope it counts uncertain
	// exclusions (see SkippedSource), which keep the status PARTIAL.
	SkippedSource       int      `json:"skipped_source"`
	SkippedSourceSample []string `json:"skipped_source_sample,omitempty"`
}

// Failures counts the failed rules.
func (r Report) Failures() int { return len(r.Findings) }

// CheckTree checks every file of a tree against the contract: each in-scope
// source file belongs to a part, code uses other parts only through declared
// dependencies, every active part has a file, and every source anchor that
// names a path resolves. Nothing is capped; what cannot be decided is
// counted as unknown, so the status is never VERIFIED by omission.
func CheckTree(c projectcontext.Contract, t Tree) (Report, error) {
	if c.Compiled != nil {
		if t.Read == nil {
			return Report{Commit: t.Commit, Findings: []Finding{}, Unknown: []Finding{}, UnknownCounts: map[string]int{}, Languages: map[string]LanguageCount{}, UnimplementedParts: []string{}}, errNoReader
		}
		x, err := Extract(t, ExtractOptions{})
		if err != nil {
			return Report{Commit: t.Commit, Findings: []Finding{}, Unknown: []Finding{}, UnknownCounts: map[string]int{}, Languages: map[string]LanguageCount{}, UnimplementedParts: []string{}}, err
		}
		return CheckExtraction(c, x)
	}
	if len(t.Files) == 0 && len(t.Entries) > 0 {
		for _, e := range t.Entries {
			t.Files = append(t.Files, e.Path)
		}
	}
	r := Report{Legacy: true, Commit: t.Commit, Contract: fmt.Sprintf("%s rev %d", c.ID, c.Revision), Findings: []Finding{}, Unknown: []Finding{}, UnknownCounts: map[string]int{}, Languages: map[string]LanguageCount{}, UnimplementedParts: []string{}}
	if t.Read == nil {
		return r, fmt.Errorf("archconform: tree has no reader")
	}
	// In a legacy check a symlink's blob text is not the referenced
	// source. Keep links and submodules in the listing, but unread.
	nonRegular := map[string]bool{}
	for _, e := range t.Entries {
		if e.Mode == modeSymlink || e.Mode == modeSubmodule {
			nonRegular[e.Path] = true
		}
	}
	regularPaths := func(paths []string) []string {
		if len(nonRegular) == 0 {
			return paths
		}
		regular := make([]string, 0, len(paths))
		for _, p := range paths {
			if !nonRegular[p] {
				regular = append(regular, p)
			}
		}
		return regular
	}
	if len(nonRegular) > 0 {
		read := t.Read
		t.Read = func(paths []string) (map[string]string, error) {
			return read(regularPaths(paths))
		}
	}
	m := NewMap(c)
	files := append([]string(nil), t.Files...)
	sort.Strings(files)
	modules, err := ReadGoModules(files, t.Read)
	if err != nil {
		return r, err
	}
	res, err := treeResolution(files, modules, t.Read)
	if err != nil {
		return r, err
	}
	used := map[string]bool{}
	var queue []string
	// skipped are queued files outside the ownership scope: their imports
	// are read, but they are not counted as in-scope files.
	skipped := map[string]bool{}
	for _, f := range files {
		if f == "" || strings.HasPrefix(f, ".marshal/") || f == ".marshal" {
			continue
		}
		r.Files++
		owner := m.Owner(f)
		// A file several parts name implements each of them.
		for _, o := range m.Owners(f) {
			for _, x := range m.ancestors(o) {
				used[x] = true
			}
		}
		if SkippedSource(f) {
			r.SkippedSource++
			if len(r.SkippedSourceSample) < 12 {
				r.SkippedSourceSample = append(r.SkippedSourceSample, f)
			}
			if _, adapter := Language(f); adapter && owner != "" {
				skipped[f] = true
				queue = append(queue, f)
			}
			continue
		}
		if !InScope(f) {
			if owner == "" {
				r.UnownedOther++
				if len(r.UnownedOtherSample) < 12 {
					r.UnownedOtherSample = append(r.UnownedOtherSample, f)
				}
			}
			continue
		}
		r.InScope++
		language, adapter := Language(f)
		count := r.Languages[language]
		count.Files++
		count.Adapter = adapter
		r.Languages[language] = count
		if owner == "" {
			r.Findings = append(r.Findings, Finding{Kind: KindUnowned, File: f})
			continue
		}
		if !adapter {
			r.Unknown = append(r.Unknown, Finding{Kind: KindNoAdapter, File: f, Part: owner, Reason: language})
			continue
		}
		queue = append(queue, f)
	}
	for start := 0; start < len(queue); start += ReadChunk {
		chunk := queue[start:min(start+ReadChunk, len(queue))]
		seen := make(map[string]string, len(chunk))
		var importUnknowns []Finding
		err := t.visitImports(regularPaths(chunk), func(f, text, unread string) {
			seen[f] = unread
			if unread != "" {
				return
			}
			findings, unknowns := CheckFilesIn(m, []string{f}, nil, res, func(p string) (string, bool) { return text, p == f })
			importUnknowns = append(importUnknowns, unknowns...)
			for _, finding := range findings {
				if finding.Kind == KindUndeclaredDependency {
					r.Edges = append(r.Edges, finding)
				} else {
					r.Findings = append(r.Findings, finding)
				}
			}
			if !skipped[f] {
				language, _ := Language(f)
				count := r.Languages[language]
				count.Checked++
				r.Languages[language] = count
				r.Checked++
			}
		})
		if err != nil {
			return r, err
		}
		for _, f := range chunk {
			why, ok := seen[f]
			if nonRegular[f] {
				why = "not a regular file"
			} else if !ok {
				why = "too large or not a regular file"
			}
			if why != "" {
				r.Unknown = append(r.Unknown, Finding{Kind: KindUnread, File: f, Part: m.Owner(f), Reason: why})
			}
		}
		r.Unknown = append(r.Unknown, importUnknowns...)
	}
	if m.EnforcesDependencies() {
		r.Findings = append(r.Findings, r.Edges...)
	} else if len(r.Edges) > 0 {
		r.Unknown = append(r.Unknown, Finding{Kind: KindLegacyDependencies})
		r.Unknown = append(r.Unknown, r.Edges...)
	}
	for _, v := range c.Components {
		if !v.Removed && !used[v.ID] {
			r.UnimplementedParts = append(r.UnimplementedParts, v.ID)
			r.Unknown = append(r.Unknown, Finding{Kind: KindUnimplemented, Part: v.ID})
		}
	}
	anchors, err := checkAnchors(c.SourceAnchors, files, t.Read, false)
	if err != nil {
		return r, err
	}
	if r.SkippedSource > 0 {
		r.Unknown = append(r.Unknown, Finding{Kind: KindSkippedSource, File: r.SkippedSourceSample[0], Reason: fmt.Sprintf("%d source file(s)", r.SkippedSource)})
	}
	for _, f := range anchors {
		if f.Kind == KindMissingAnchor {
			r.Findings = append(r.Findings, f)
		} else {
			r.Unknown = append(r.Unknown, f)
		}
	}
	for _, f := range r.Unknown {
		r.UnknownCounts[f.Kind]++
	}
	r.Status = StatusOf(r.Findings, r.Unknown)
	return r, nil
}

// treeResolution is what the whole tree says about how it names its own
// code: its Go modules, its Python layout, top-level directories, packages
// under src/ or lib/, the path settings of every tsconfig or jsconfig, and
// the names of its package.json packages.
func treeResolution(files []string, modules GoModules, read func([]string) (map[string]string, error)) (Resolution, error) {
	res := Resolution{Modules: modules, Roots: map[string]bool{}, PythonRoots: map[string]bool{}, Packages: map[string]bool{}, Python: NewPythonLayout(files)}
	var configs, packages []string
	for _, f := range files {
		if !treeFile(f) {
			continue
		}
		parts := strings.Split(clean(f), "/")
		if len(parts) > 1 {
			res.Roots[parts[0]] = true
		}
		if len(parts) > 2 && (parts[0] == "src" || parts[0] == "lib") {
			res.PythonRoots[parts[1]] = true
		} else if len(parts) == 2 && (parts[0] == "src" || parts[0] == "lib") && strings.HasSuffix(parts[1], ".py") {
			res.PythonRoots[strings.TrimSuffix(parts[1], ".py")] = true
		}
		switch base := path.Base(f); {
		case base == "package.json":
			packages = append(packages, f)
		case pathConfigName.MatchString(base):
			configs = append(configs, f)
		}
	}
	wanted := append(append([]string(nil), configs...), packages...)
	texts := map[string]string{}
	for start := 0; start < len(wanted); start += ReadChunk {
		chunk, err := read(wanted[start:min(start+ReadChunk, len(wanted))])
		if err != nil {
			return res, err
		}
		for f, text := range chunk {
			texts[f] = text
		}
	}
	for _, f := range configs {
		aliases, baseURL := pathConfig(texts[f])
		c := PathConfig{Dir: path.Dir(clean(f)), Aliases: aliases}
		if baseURL != "" {
			c.BaseNames = baseNames(files, clean(path.Join(c.Dir, baseURL)))
		}
		if len(c.Aliases) > 0 || len(c.BaseNames) > 0 {
			res.Configs = append(res.Configs, c)
		}
	}
	for _, f := range packages {
		var pkg struct {
			Name string `json:"name"`
		}
		if json.Unmarshal([]byte(texts[f]), &pkg) == nil && pkg.Name != "" {
			res.Packages[pkg.Name] = true
		}
	}
	return res, nil
}

// pathConfigName matches tsconfig.json, jsconfig.json and variants such as
// tsconfig.base.json or tsconfig.app.json.
var pathConfigName = regexp.MustCompile(`^(?:ts|js)config(?:\.[^/]*)?\.json$`)

// baseNames are the names directly under base that a bare specifier can
// start with under that baseUrl: every directory, and every JavaScript or
// TypeScript file without its extension.
func baseNames(files []string, base string) map[string]bool {
	names := map[string]bool{}
	for _, f := range files {
		if !treeFile(f) {
			continue
		}
		rel := clean(f)
		if base != "." {
			var ok bool
			if rel, ok = strings.CutPrefix(rel, base+"/"); !ok {
				continue
			}
		}
		if first, _, nested := strings.Cut(rel, "/"); nested {
			names[first] = true
		} else if language, adapter := Language(rel); adapter && language != "Go" && language != "Python" {
			names[strings.TrimSuffix(rel, path.Ext(rel))] = true
		}
	}
	return names
}

// pathConfig reads the keys of compilerOptions.paths and the baseUrl of a
// tsconfig.json or jsconfig.json. Comments and trailing commas, which those
// files allow, are dropped first; a file that still does not parse names
// nothing.
func pathConfig(text string) (aliases []string, baseURL string) {
	var config struct {
		CompilerOptions struct {
			BaseURL string                     `json:"baseUrl"`
			Paths   map[string]json.RawMessage `json:"paths"`
		} `json:"compilerOptions"`
	}
	if json.Unmarshal(stripJSONC(text), &config) != nil {
		return nil, ""
	}
	for key := range config.CompilerOptions.Paths {
		aliases = append(aliases, key)
	}
	sort.Strings(aliases)
	return aliases, strings.TrimSpace(config.CompilerOptions.BaseURL)
}

// stripJSONC blanks comments and trailing commas outside JSON strings.
func stripJSONC(text string) []byte {
	b := []byte(text)
	in := false
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case in && c == '\\':
			i++
		case c == '"':
			in = !in
		case !in && c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		case !in && c == '/' && i+1 < len(b) && b[i+1] == '*':
			end := strings.Index(text[i+2:], "*/")
			stop := len(b)
			if end >= 0 {
				stop = i + 2 + end + 2
			}
			for j := i; j < stop; j++ {
				if b[j] != '\n' {
					b[j] = ' '
				}
			}
			i = stop - 1
		}
	}
	in = false
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case in && c == '\\':
			i++
		case c == '"':
			in = !in
		case !in && c == ',':
			next := i + 1
			for next < len(b) && (b[next] == ' ' || b[next] == '\t' || b[next] == '\r' || b[next] == '\n') {
				next++
			}
			if next < len(b) && (b[next] == '}' || b[next] == ']') {
				b[i] = ' '
			}
		}
	}

	return b
}

// GoModFiles are the go.mod files among a tree's files that resolve its Go
// imports: every one outside the skipped directories.
func GoModFiles(files []string) []string {
	var out []string
	for _, f := range files {
		if path.Base(f) == "go.mod" && treeFile(f) {
			out = append(out, f)
		}
	}
	return out
}

// ReadGoModules reads every go.mod among files (see GoModFiles) and maps
// each module path to its directory. The whole-tree check and the gates
// resolve Go imports by this same map.
func ReadGoModules(files []string, read func([]string) (map[string]string, error)) (GoModules, error) {
	modules := GoModules{}
	gomods := GoModFiles(files)
	if len(gomods) == 0 {
		return modules, nil
	}
	texts, err := read(gomods)
	if err != nil {
		return nil, err
	}
	for _, f := range gomods {
		if module := GoModule(texts[f]); module != "" {
			modules[module] = path.Dir(f)
		}
	}
	return modules, nil
}

// StatusOf is DRIFTED with any failure, else PARTIAL with any unknown, else
// VERIFIED.
func StatusOf(failures, unknowns []Finding) Status {
	switch {
	case len(failures) > 0:
		return Drifted
	case len(unknowns) > 0:
		return Partial
	}
	return Verified
}

// treeFile reports whether a path lies outside skipped directories.
func treeFile(p string) bool {
	dirs := strings.Split(clean(p), "/")
	for _, d := range dirs[:len(dirs)-1] {
		if strings.HasPrefix(d, ".") || SkippedDir(d) {
			return false
		}
	}
	return true
}

// Cite is a reference to a repository file, optionally to a line or range.
type Cite struct {
	Path       string
	Start, End int // 0 when the cite names the whole file
}

var citePattern = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_./-]*)(?::([0-9]+)(?:-([0-9]+))?)?$`)

// ParseCite reads "path", "path:line" or "path:first-last". ok is false for
// text that names no repository path: a bare path must contain "/" or carry
// a line, so a word such as "Store" or "v1.2" is not taken for a file.
func ParseCite(ref string) (Cite, bool) {
	m := citePattern.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil || strings.Contains(m[1], "..") || strings.HasSuffix(m[1], "/") {
		return Cite{}, false
	}
	c := Cite{Path: clean(m[1])}
	if m[2] == "" {
		if !strings.Contains(m[1], "/") || path.Ext(m[1]) == "" {
			return Cite{}, false
		}
		return c, true
	}
	if path.Ext(m[1]) == "" && !strings.Contains(m[1], "/") {
		return Cite{}, false
	}
	start, err := strconv.Atoi(m[2])
	if err != nil || start < 1 {
		return Cite{}, false
	}
	end := start
	if m[3] != "" {
		if end, err = strconv.Atoi(m[3]); err != nil || end < start {
			return Cite{}, false
		}
	}
	c.Start, c.End = start, end
	return c, true
}

// Resolve reports why a cite does not hold in text, or "" when it does: the
// file must exist and the cited lines must lie inside it.
func (c Cite) Resolve(text string, exists bool) string {
	lines := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
	}
	return c.ResolveLines(lines, exists)
}

// ResolveLines is Resolve for a file of the given number of lines (a last
// line with no line break counts), so a caller can count them as it streams
// the file instead of holding it whole.
func (c Cite) ResolveLines(lines int, exists bool) string {
	if !exists {
		return "no such file"
	}
	if c.Start == 0 {
		return ""
	}
	if c.End > lines {
		return fmt.Sprintf("the file has %d lines", lines)
	}
	return ""
}

var lineRefPattern = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_./-]*):[0-9][0-9-]*$`)

// LooksLikeCite reports whether ref has the shape of a file-line reference
// ("calc.py:2", "pkg/x.go:3-1"): a path with an extension or a "/", then ":"
// and a digit. A ref of that shape that ParseCite refuses (line 0, a range
// that runs backwards) is malformed, never a reference to skip.
func LooksLikeCite(ref string) bool {
	m := lineRefPattern.FindStringSubmatch(strings.TrimSpace(ref))
	return m != nil && (strings.Contains(m[1], "/") || path.Ext(m[1]) != "")
}

// MalformedCite reports whether ref looks like a file-line reference but is
// not a valid one.
func MalformedCite(ref string) bool {
	if !LooksLikeCite(ref) {
		return false
	}
	_, ok := ParseCite(ref)
	return !ok
}

// anchorHead is the first word of a source anchor, where its cite is.
func anchorHead(anchor string) string {
	fields := strings.Fields(anchor)
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimRight(fields[0], ",;")
}

// AnchorCite reads the cite at the start of a source anchor such as
// "calc.go:1-4 package calc, func Add".
func AnchorCite(anchor string) (Cite, bool) {
	head := anchorHead(anchor)
	if head == "" {
		return Cite{}, false
	}
	return ParseCite(head)
}

const malformedAnchor = "the line reference is malformed (lines start at 1 and a range runs forward)"

// checkAnchors resolves each source anchor that names a path. An anchor that
// names none is unknown, never a pass.
func checkAnchors(anchors, files []string, read func([]string) (map[string]string, error), symbols bool) ([]Finding, error) {
	if len(anchors) == 0 {
		return nil, nil
	}
	present := map[string]bool{}
	for _, f := range files {
		present[f] = true
	}
	var paths []string
	cites := map[string]Cite{}
	type symbolRef struct{ file, symbol string }
	refs := map[string]symbolRef{}
	for _, a := range anchors {
		if file, symbol, ok := ParseSymbolAnchor(anchorHead(a)); ok && symbols {
			refs[a] = symbolRef{file, symbol}
			if present[file] {
				paths = append(paths, file)
			}
			continue
		}
		if c, ok := AnchorCite(a); ok {
			cites[a] = c
			if present[c.Path] {
				paths = append(paths, c.Path)
			}
		}
	}
	texts := map[string]string{}
	if len(paths) > 0 {
		var err error
		if texts, err = read(paths); err != nil {
			return nil, err
		}
	}
	var out []Finding
	for _, a := range anchors {
		if ref, ok := refs[a]; ok {
			text, readable := texts[ref.file]
			if f := symbolFinding(a, ref.file, ref.symbol, text, present[ref.file], readable); f != nil {
				out = append(out, *f)
			}
			continue
		}
		c, ok := cites[a]
		if !ok {
			if symbols && malformedSymbol(anchorHead(a)) {
				out = append(out, Finding{Kind: KindMissingAnchor, File: a, Reason: malformedSymbolAnchor})
			} else if MalformedCite(anchorHead(a)) {
				out = append(out, Finding{Kind: KindMissingAnchor, File: a, Reason: malformedAnchor})
			} else {
				out = append(out, Finding{Kind: KindUnverifiedAnchor, File: a})
			}
			continue
		}
		text, readable := texts[c.Path]
		if present[c.Path] && !readable {
			out = append(out, Finding{Kind: KindUnread, File: c.Path, Reason: "anchor file is unavailable, too large or not a regular file"})
			continue
		}
		if why := c.Resolve(text, present[c.Path]); why != "" {
			out = append(out, Finding{Kind: KindMissingAnchor, File: a, Reason: why})
		}
	}
	return out, nil
}

// CheckAnchors resolves legacy line anchors. The reader distinguishes
// absent files (fs.ErrNotExist) from files whose contents are unavailable.
func CheckAnchors(anchors []string, read func(string) (string, error)) (problems, unverified []Finding) {
	for _, a := range anchors {
		c, ok := AnchorCite(a)
		if !ok {
			if MalformedCite(anchorHead(a)) {
				problems = append(problems, Finding{Kind: KindMissingAnchor, File: a, Reason: malformedAnchor})
			} else {
				unverified = append(unverified, Finding{Kind: KindUnverifiedAnchor, File: a})
			}
			continue
		}
		text, err := read(c.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			problems = append(problems, Finding{Kind: KindUnread, File: c.Path, Reason: err.Error()})
		} else if why := c.Resolve(text, err == nil); why != "" {
			problems = append(problems, Finding{Kind: KindMissingAnchor, File: a, Reason: why})
		}
	}
	return problems, unverified
}
