package archconform

import (
	"fmt"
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
}

// ReadChunk is how many files CheckTree asks Read for at a time.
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
}

// Failures counts the failed rules.
func (r Report) Failures() int { return len(r.Findings) }

// CheckTree checks every file of a tree against the contract: each in-scope
// source file belongs to a part, code uses other parts only through declared
// dependencies, every active part has a file, and every source anchor that
// names a path resolves. Nothing is capped; what cannot be decided is
// counted as unknown, so the status is never VERIFIED by omission.
func CheckTree(c projectcontext.Contract, t Tree) (Report, error) {
	r := Report{Commit: t.Commit, Contract: fmt.Sprintf("%s rev %d", c.ID, c.Revision), Findings: []Finding{}, Unknown: []Finding{}, UnknownCounts: map[string]int{}, Languages: map[string]LanguageCount{}, UnimplementedParts: []string{}}
	if t.Read == nil {
		return r, fmt.Errorf("archconform: tree has no reader")
	}
	m := NewMap(c)
	files := append([]string(nil), t.Files...)
	sort.Strings(files)
	modules, err := ReadGoModules(files, t.Read)
	if err != nil {
		return r, err
	}
	used := map[string]bool{}
	var queue []string
	for _, f := range files {
		if f == "" || strings.HasPrefix(f, ".marshal/") || f == ".marshal" {
			continue
		}
		r.Files++
		owner := m.Owner(f)
		if owner != "" {
			for _, x := range m.ancestors(owner) {
				used[x] = true
			}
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
		texts, err := t.Read(chunk)
		if err != nil {
			return r, err
		}
		for _, f := range chunk {
			if _, ok := texts[f]; !ok {
				r.Unknown = append(r.Unknown, Finding{Kind: KindUnread, File: f, Part: m.Owner(f), Reason: "too large or not a regular file"})
			}
		}
		findings, unknowns := CheckFiles(m, chunk, nil, modules, func(p string) (string, bool) { text, ok := texts[p]; return text, ok })
		r.Unknown = append(r.Unknown, unknowns...)
		for _, f := range findings {
			if f.Kind == KindUndeclaredDependency {
				r.Edges = append(r.Edges, f)
			} else {
				r.Findings = append(r.Findings, f)
			}
		}
		for _, f := range chunk {
			if _, ok := texts[f]; ok {
				language, _ := Language(f)
				count := r.Languages[language]
				count.Checked++
				r.Languages[language] = count
				r.Checked++
			}
		}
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
	anchors, err := checkAnchors(c.SourceAnchors, files, t.Read)
	if err != nil {
		return r, err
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
	if !exists {
		return "no such file"
	}
	if c.Start == 0 {
		return ""
	}
	lines := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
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
func checkAnchors(anchors, files []string, read func([]string) (map[string]string, error)) ([]Finding, error) {
	if len(anchors) == 0 {
		return nil, nil
	}
	present := map[string]bool{}
	for _, f := range files {
		present[f] = true
	}
	var paths []string
	cites := map[string]Cite{}
	for _, a := range anchors {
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
		c, ok := cites[a]
		if !ok {
			if MalformedCite(anchorHead(a)) {
				out = append(out, Finding{Kind: KindMissingAnchor, File: a, Reason: malformedAnchor})
			} else {
				out = append(out, Finding{Kind: KindUnverifiedAnchor, File: a})
			}
			continue
		}
		text, readable := texts[c.Path]
		if present[c.Path] && !readable {
			out = append(out, Finding{Kind: KindUnread, File: c.Path, Reason: "anchor file too large or not a regular file"})
			continue
		}
		if why := c.Resolve(text, present[c.Path]); why != "" {
			out = append(out, Finding{Kind: KindMissingAnchor, File: a, Reason: why})
		}
	}
	return out, nil
}

// CheckAnchors resolves a contract's source anchors against one reader of
// the files they name; exists reports whether a path is a file there.
func CheckAnchors(anchors []string, read Source) (missing, unverified []Finding) {
	for _, a := range anchors {
		c, ok := AnchorCite(a)
		if !ok {
			if MalformedCite(anchorHead(a)) {
				missing = append(missing, Finding{Kind: KindMissingAnchor, File: a, Reason: malformedAnchor})
			} else {
				unverified = append(unverified, Finding{Kind: KindUnverifiedAnchor, File: a})
			}
			continue
		}
		text, exists := read(c.Path)
		if why := c.Resolve(text, exists); why != "" {
			missing = append(missing, Finding{Kind: KindMissingAnchor, File: a, Reason: why})
		}
	}
	return missing, unverified
}
