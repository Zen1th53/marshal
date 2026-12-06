package archconform

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// The limits of a structure-only draft. A draft is as fine as the tree
// allows while it stays inside all three.
const (
	// SkeletonParts is the most parts a structure-only draft holds.
	SkeletonParts = 90
	// SkeletonBytes is the largest compiled structure-only draft.
	SkeletonBytes = 48 << 10
	// SkeletonNamingBytes keeps the encoded arguments for naming the draft
	// within 15 KiB, with at least 1 KiB reserved for the frame envelope.
	SkeletonNamingBytes = 15 << 10
	// skeletonMisses is how many directories may fail to fit, by size,
	// before the draft is done.
	skeletonMisses = 8
)

// NotDescribed opens the responsibility of a part no one described yet: the
// text after it is only what Marshal counted.
const NotDescribed = "Not described"

// ErrNoSource reports a tree with no source file to draft parts from.
var ErrNoSource = errors.New("archconform: the project holds no source file to draft parts from")

// SkeletonOptions are the limits of one draft; a zero value means the
// limit of the same name above.
type SkeletonOptions struct {
	MaxParts       int
	MaxBytes       int
	MaxNamingBytes int
}

// StructureDraft is an architecture Marshal drafted from the tree alone.
type StructureDraft struct {
	// Compilation is the draft, compiled and checked like any other.
	Compilation
	// Opened are the directories split into their parts, in the order
	// they were opened.
	Opened []string
	// NamingBytes is the size of the draft as a submission that names its
	// parts and changes nothing else.
	NamingBytes int
}

// skeletonPart is one part of a draft in the making.
type skeletonPart struct {
	// paths are the ownership paths the part lists. dir is the directory
	// the part describes before its ownership paths are expressed.
	paths  []string
	dir    string
	direct bool
	// bottom is the directory whose children the part opens into.
	bottom string
	files  int
	// opens reports whether opening the part gives more than one part.
	opens bool
	// merged counts the smallest top-level areas combined into the last part.
	merged int
}

type skeletonTree struct {
	// total and direct count the in-scope files at or below a directory
	// and directly in it; kids are its child directories that hold any.
	total, direct map[string]int
	kids          map[string][]string
	// buildRoot marks a directory that holds a build manifest.
	buildRoot map[string]bool
	// languages counts the in-scope files below a directory, and
	// directLanguages those directly in it, by language.
	languages, directLanguages map[string]map[string]int
}

func skeletonDirs(s *Snapshot) *skeletonTree {
	t := &skeletonTree{total: map[string]int{}, direct: map[string]int{}, kids: map[string][]string{}, buildRoot: map[string]bool{},
		languages: map[string]map[string]int{}, directLanguages: map[string]map[string]int{}}
	seen := map[string]bool{}
	count := func(in map[string]map[string]int, dir, language string) {
		if in[dir] == nil {
			in[dir] = map[string]int{}
		}
		in[dir][language]++
	}
	for _, f := range s.files {
		switch path.Base(f) {
		case "go.mod", "package.json", "pyproject.toml":
			t.buildRoot[path.Dir(f)] = true
		}
		if !s.scope.InScope(f) {
			continue
		}
		language, _ := Language(f)
		dir := path.Dir(f)
		t.direct[dir]++
		count(t.directLanguages, dir, language)
		for d := dir; ; d = path.Dir(d) {
			t.total[d]++
			count(t.languages, d, language)
			if d == "." {
				break
			}
			if !seen[d] {
				seen[d] = true
				t.kids[path.Dir(d)] = append(t.kids[path.Dir(d)], d)
			}
		}
	}
	for _, kids := range t.kids {
		sort.Strings(kids)
	}
	return t
}

// node is the part a child directory makes. A chain of directories that
// hold one directory and no file is one node; it is listed by its first
// build root, or by the top of the chain.
func (t *skeletonTree) node(dir string) skeletonPart {
	listed, cur := "", dir
	for {
		if listed == "" && t.buildRoot[cur] {
			listed = cur
		}
		if t.direct[cur] != 0 || len(t.kids[cur]) != 1 {
			break
		}
		cur = t.kids[cur][0]
	}
	if listed == "" {
		listed = dir
	}
	kids := len(t.kids[cur])
	return skeletonPart{paths: t.directoryPaths(listed), dir: listed, bottom: cur, files: t.total[dir], opens: kids > 1 || kids == 1 && t.direct[cur] > 0}
}

// A directory whose last component is a literal "*" would be parsed as a
// selector for its parent. List its direct files and children explicitly.
func (t *skeletonTree) directoryPaths(dir string) []string {
	if _, selector := projectcontext.DirectFiles(dir); !selector {
		return []string{dir}
	}
	var paths []string
	if t.direct[dir] > 0 {
		paths = append(paths, dir+"/*")
	}
	for _, child := range t.kids[dir] {
		paths = append(paths, t.directoryPaths(child)...)
	}
	return paths
}

// open is the parts a directory splits into: its direct files as one part,
// so a package directory is never split, and one part per child directory.
func (t *skeletonTree) open(dir string) []skeletonPart {
	var out []skeletonPart
	if n := t.direct[dir]; n > 0 {
		selector := "*"
		if dir != "." {
			selector = dir + "/*"
		}
		out = append(out, skeletonPart{paths: []string{selector}, dir: dir, direct: true, files: n})
	}
	for _, kid := range t.kids[dir] {
		out = append(out, t.node(kid))
	}
	return out
}

// skeletonID names an ownership path, including direct-files selectors.
func skeletonID(p string) string {
	if dir, ok := projectcontext.DirectFiles(p); ok {
		p = dir
	}
	return skeletonDirID(p)
}

// skeletonDirID names a literal directory, with no slash in the identifier.
func skeletonDirID(p string) string {
	if p == "." || p == "" {
		return "root"
	}
	b := []byte(p)
	for i, ch := range b {
		switch {
		case ch == '/':
			b[i] = '-'
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '.', ch == '_', ch == '-':
		default:
			b[i] = '_'
		}
	}
	return string(b)
}

// skeletonText is the responsibility of a part no one described: what
// Marshal counted there, under the NotDescribed label.
func skeletonText(place string, files int, languages map[string]int) string {
	names := make([]string, 0, len(languages))
	for l := range languages {
		names = append(names, l)
	}
	sort.Slice(names, func(i, j int) bool {
		if languages[names[i]] != languages[names[j]] {
			return languages[names[i]] > languages[names[j]]
		}
		return names[i] < names[j]
	})
	noun := "files"
	if files == 1 {
		noun = "file"
	}
	if len(names) == 1 {
		return fmt.Sprintf("%s: %d %s %s %s", NotDescribed, files, names[0], noun, place)
	}
	if len(names) > 3 {
		names = names[:3]
	}
	counted := make([]string, len(names))
	for i, l := range names {
		counted[i] = fmt.Sprintf("%s %d", l, languages[l])
	}
	return fmt.Sprintf("%s: %d %s %s (%s)", NotDescribed, files, noun, place, strings.Join(counted, ", "))
}

func (t *skeletonTree) components(parts []skeletonPart) []projectcontext.Component {
	sorted := append([]skeletonPart(nil), parts...)
	sort.Slice(sorted, func(i, j int) bool {
		if (sorted[i].merged > 0) != (sorted[j].merged > 0) {
			return sorted[j].merged > 0
		}
		return sorted[i].paths[0] < sorted[j].paths[0]
	})
	taken := map[string]bool{}
	out := make([]projectcontext.Component, 0, len(sorted))
	for _, p := range sorted {
		id, text := "", ""
		switch {
		case p.merged > 0:
			id, text = "rest", fmt.Sprintf("%s: %d files in %d smaller directories", NotDescribed, p.files, p.merged)
		case p.direct:
			place := "directly in " + p.dir
			if p.dir == "." {
				place = "at the top of the project"
			}
			id, text = skeletonDirID(p.dir), skeletonText(place, p.files, t.directLanguages[p.dir])
		default:
			id, text = skeletonDirID(p.dir), skeletonText("in "+p.dir, p.files, t.languages[p.dir])
		}
		// Two paths can give one identifier; the later one in path order
		// takes the next free number.
		for base, n := id, 2; taken[id]; n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		taken[id] = true
		out = append(out, projectcontext.Component{ID: id, Responsibility: text, Paths: append([]string(nil), p.paths...)})
	}
	return out
}

// NamingBytes is the size of a contract as the submission a model sends to
// name its parts: the draft without what Marshal writes itself, as the
// arguments of one submit request once they are encoded into its frame.
func NamingBytes(c projectcontext.Contract) (int, error) {
	c.Compiled, c.ExplicitDependencies = nil, false
	components := make([]projectcontext.Component, len(c.Components))
	for i, v := range c.Components {
		components[i] = projectcontext.Component{ID: v.ID, Responsibility: v.Responsibility, Paths: v.Paths, Parent: v.Parent, Removed: v.Removed, Covers: v.Covers, PlannedDependencies: v.PlannedDependencies}
	}
	c.Components = components
	var stated []projectcontext.Connection
	for _, conn := range c.Connections {
		if conn.Kind != projectcontext.ConnectionImport {
			stated = append(stated, conn)
		}
	}
	c.Connections = stated
	type proposal struct {
		Action          string                  `json:"action"`
		ExpectedVersion int64                   `json:"expected_version"`
		Contract        projectcontext.Contract `json:"contract"`
	}
	args, err := json.Marshal(struct {
		SubmissionID string   `json:"submission_id"`
		Proposal     proposal `json:"proposal"`
	}{strings.Repeat("0", 32), proposal{"project-contract", c.Revision - 1, c}})
	if err != nil {
		return 0, err
	}
	// A frame carries the arguments as one JSON string.
	framed, err := json.Marshal(string(args))
	return len(framed), err
}

type skeletonBuild struct {
	base projectcontext.Contract
	x    *Extraction
	tree *skeletonTree
	opt  SkeletonOptions
}

// measure compiles one grouping and reports whether it is inside the limits.
func (b *skeletonBuild) measure(parts []skeletonPart) (Compilation, int, bool, error) {
	c := b.base
	c.Components = b.tree.components(parts)
	compiled, err := compileFacts(c, b.x)
	if err != nil {
		return compiled, 0, false, err
	}
	naming, err := NamingBytes(compiled.Contract)
	if err != nil {
		return compiled, 0, false, err
	}
	return compiled, naming, len(parts) <= b.opt.MaxParts && compiled.Bytes <= b.opt.MaxBytes && naming <= b.opt.MaxNamingBytes, nil
}

func skeletonLarger(a, b skeletonPart) bool {
	if a.files != b.files {
		return a.files > b.files
	}
	return a.paths[0] < b.paths[0]
}

// Skeleton drafts a complete architecture from one extraction and nothing
// else: no model is asked. The parts are the top-level directories; the
// largest part that can be opened is then opened into its own directories,
// again and again, while the compiled draft stays inside the limits. The
// direct files of an opened directory are one part. Every identifier comes
// from a path and every responsibility is a count under NotDescribed, so
// the same tree always gives the same draft. base supplies everything of
// the contract but its parts; the draft is compiled like any other, so its
// dependencies are exactly the uses the code has.
func Skeleton(base projectcontext.Contract, x *Extraction, opt SkeletonOptions) (StructureDraft, error) {
	if opt.MaxParts <= 0 {
		opt.MaxParts = SkeletonParts
	}
	if opt.MaxBytes <= 0 {
		opt.MaxBytes = SkeletonBytes
	}
	if opt.MaxNamingBytes <= 0 {
		opt.MaxNamingBytes = SkeletonNamingBytes
	}
	base.Connections, base.SourceAnchors = nil, nil
	b := &skeletonBuild{base: base, x: x, tree: skeletonDirs(x.snap), opt: opt}
	parts := b.tree.open(".")
	if len(parts) == 0 {
		return StructureDraft{}, ErrNoSource
	}
	_, _, fits, err := b.measure(parts)
	if err != nil {
		return StructureDraft{}, err
	}
	var opened []string
	if !fits {
		// More top-level directories than a draft may hold: the smallest
		// ones share the last part.
		if parts, err = b.merge(parts); err != nil {
			return StructureDraft{}, err
		}
	}
	closed := map[string]bool{}
	for misses := 0; misses < skeletonMisses; {
		pick := -1
		for i, p := range parts {
			if p.opens && !closed[p.bottom] && (pick < 0 || skeletonLarger(p, parts[pick])) {
				pick = i
			}
		}
		if pick < 0 {
			break
		}
		node := parts[pick]
		next := append(append(append([]skeletonPart(nil), parts[:pick]...), b.tree.open(node.bottom)...), parts[pick+1:]...)
		closed[node.bottom] = true
		if len(next) > opt.MaxParts {
			continue
		}
		_, _, fits, err := b.measure(next)
		if err != nil {
			return StructureDraft{}, err
		}
		if !fits {
			misses++
			continue
		}
		parts, opened = next, append(opened, node.bottom)
	}
	c := b.base
	c.Components = b.tree.components(parts)
	compiled, err := CompileExtraction(c, x)
	if err != nil {
		return StructureDraft{}, err
	}
	naming, err := NamingBytes(compiled.Contract)
	if err != nil {
		return StructureDraft{}, err
	}
	return StructureDraft{Compilation: compiled, Opened: opened, NamingBytes: naming}, nil
}

// merge keeps the largest top-level parts and puts the rest into one part,
// with fewer kept until the draft is inside the limits.
func (b *skeletonBuild) merge(parts []skeletonPart) ([]skeletonPart, error) {
	sorted := append([]skeletonPart(nil), parts...)
	sort.Slice(sorted, func(i, j int) bool { return skeletonLarger(sorted[i], sorted[j]) })
	keep := len(sorted) - 2
	if keep > b.opt.MaxParts-1 {
		keep = b.opt.MaxParts - 1
	}
	if keep < 0 {
		keep = 0
	}
	for {
		rest := skeletonPart{merged: len(sorted) - keep}
		for _, p := range sorted[keep:] {
			rest.paths = append(rest.paths, p.paths...)
			rest.files += p.files
		}
		sort.Strings(rest.paths)
		out := append(append([]skeletonPart(nil), sorted[:keep]...), rest)
		_, _, fits, err := b.measure(out)
		if err != nil {
			return nil, err
		}
		if fits {
			return out, nil
		}
		if keep == 0 {
			break
		}
		keep = keep * 3 / 4
	}
	return nil, fmt.Errorf("%w: the project does not fit a structure-only draft of %d parts and %d bytes", ErrTooLarge, b.opt.MaxParts, b.opt.MaxBytes)
}

// StructureOnly reports whether no part of a contract is described yet:
// it is a draft Marshal made itself that nobody named.
func StructureOnly(c projectcontext.Contract) bool {
	parts := 0
	for _, v := range c.Components {
		if v.Removed {
			continue
		}
		if !strings.HasPrefix(v.Responsibility, NotDescribed+": ") {
			return false
		}
		parts++
	}
	return parts > 0
}

// Share is n of total as a whole percentage, 0 when there is no total.
func Share(n, total int) int {
	if total <= 0 {
		return 0
	}
	return (n*100 + total/2) / total
}

// Text is the grouping as one line: the three figures that show a coarse
// grouping.
func (g *Grouping) Text() string {
	if g == nil || g.Parts == 0 {
		return ""
	}
	return fmt.Sprintf("Grouping: %d parts; the largest (%s) holds %d%% of the source files; %d%% of the uses between directories cross a part boundary",
		g.Parts, g.LargestPart, Share(g.LargestFiles, g.Files), Share(g.CrossingUses, g.DirectoryUses))
}

// Grouping says how coarse the grouping of a compiled contract is: a
// contract with one huge part, or one whose parts never meet, checks little.
type Grouping struct {
	// Parts is how many parts own a source file.
	Parts int `json:"parts"`
	// Files is how many source files the parts own.
	Files int `json:"files"`
	// LargestPart owns LargestFiles of them, more than any other part.
	LargestPart  string `json:"largest_part,omitempty"`
	LargestFiles int    `json:"largest_files"`
	// DirectoryUses is how many import sites name a file of another
	// directory; CrossingUses is how many of those leave their part.
	DirectoryUses int `json:"directory_uses"`
	CrossingUses  int `json:"crossing_uses"`
}

// grouping counts a contract's grouping over one extraction.
func (m *Map) grouping(x *Extraction) *Grouping {
	s := x.snap
	g := &Grouping{}
	owned := map[string]int{}
	for _, f := range s.files {
		if !s.scope.InScope(f) {
			continue
		}
		owner := m.Owner(f)
		if owner == "" {
			continue
		}
		g.Files++
		owned[owner]++
		facts := x.Files[f]
		if facts == nil {
			continue
		}
		dir := path.Dir(f)
		for _, site := range facts.Imports {
			target := site.Package
			if site.Target != "" {
				target = path.Dir(site.Target)
			}
			if target == "" || target == dir {
				continue
			}
			owners := m.siteOwners(s, facts.Language, site)
			if len(owners) == 0 {
				continue
			}
			g.DirectoryUses++
			for _, used := range owners {
				if used != owner && !m.Contains(owner, used) && !m.Contains(used, owner) {
					g.CrossingUses++
					break
				}
			}
		}
	}
	g.Parts = len(owned)
	for id, n := range owned {
		if n > g.LargestFiles || n == g.LargestFiles && id < g.LargestPart {
			g.LargestPart, g.LargestFiles = id, n
		}
	}
	return g
}
