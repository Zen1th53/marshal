package archconform

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// EngineVersion is the version of the extraction rules a compiled contract
// records.
const EngineVersion = 1

var errNoReader = errors.New("archconform: tree has no reader")

// packageOwners are the parts owning the source files an import of a
// directory names together: for a Go package its non-test files (every Go
// file when it has only tests), for a Python namespace package the modules
// directly in it. The most specific owner of each file counts, so a package
// split across parts is charged to each of them.
func (m *Map) packageOwners(s *Snapshot, dir string) []string {
	files := s.goDirs[dir]
	if len(files) == 0 {
		files = s.pyDirs[dir]
	} else {
		var lib []string
		for _, f := range files {
			if !strings.HasSuffix(f, "_test.go") {
				lib = append(lib, f)
			}
		}
		if len(lib) > 0 {
			files = lib
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		if owner := m.Owner(f); owner != "" && !seen[owner] {
			seen[owner] = true
			out = append(out, owner)
		}
	}
	sort.Strings(out)
	return out
}

// siteOwners are the parts one import site uses: the owner of the file it
// names, or the owners of the package directory it names.
func (m *Map) siteOwners(s *Snapshot, site Import) []string {
	switch {
	case site.Asset, site.External, site.Unknown != "":
		return nil
	case site.Target != "":
		if owner := m.Owner(site.Target); owner != "" {
			return []string{owner}
		}
	case site.Package != "":
		return m.packageOwners(s, site.Package)
	}
	return nil
}

// fileUses calls visit for every use of another part the imports of one
// file make, once per import site and used part. A part and the parts inside
// it are one area, so a use between them is none. It is the one routine that
// turns import sites into uses: the check reports the ones no dependency
// allows, and the compile step writes all of them down as dependencies.
func (m *Map) fileUses(s *Snapshot, owner string, facts *FileFacts, visit func(site Import, used string)) {
	if facts == nil {
		return
	}
	for _, site := range facts.Imports {
		for _, used := range m.siteOwners(s, site) {
			if used == owner || m.Contains(owner, used) || m.Contains(used, owner) {
				continue
			}
			visit(site, used)
		}
	}
}

// fileFindings are the undeclared uses and the undecided import sites of
// one file owned by owner.
func (m *Map) fileFindings(s *Snapshot, file, owner string, facts *FileFacts, observe func(used string)) (edges, unknowns []Finding) {
	if facts == nil {
		return nil, nil
	}
	if facts.Problem != nil {
		problem := *facts.Problem
		problem.Part = owner
		unknowns = append(unknowns, problem)
	}
	for _, site := range facts.Imports {
		if site.Unknown != "" {
			unknowns = append(unknowns, Finding{Kind: KindUnresolvedImport, File: file, Part: owner, Import: site.Spec, Line: site.Line, Reason: site.Unknown, Constraint: site.Constraint})
		}
	}
	seen := map[string]bool{}
	m.fileUses(s, owner, facts, func(site Import, used string) {
		if observe != nil {
			observe(used)
		}
		if seen[used] || m.Allowed(owner, used) {
			return
		}
		seen[used] = true
		edges = append(edges, Finding{Kind: KindUndeclaredDependency, File: file, Part: owner, Uses: used, Import: site.Spec, Line: site.Line, Constraint: site.Constraint})
	})
	return edges, unknowns
}

// checkFilesExact is CheckFilesIn under the exact rules: the given files are
// read and resolved against the snapshot they belong to.
func checkFilesExact(m *Map, files []string, taskParts []string, s *Snapshot, read Source) (findings, unknowns []Finding) {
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
			continue // deleted at the checked commit, or reported unread by the caller
		}
		facts := s.ExtractFile(f, text, ExtractOptions{})
		edges, undecided := m.fileFindings(s, f, owner, &facts, nil)
		findings = append(findings, edges...)
		unknowns = append(unknowns, undecided...)
	}
	return findings, unknowns
}

// CheckChanged checks some files of a snapshot under the exact rules,
// reading them through the snapshot: a symbolic link is read through, a
// submodule and a file too large to read are unread unknowns, and a file
// that is not in the snapshot (deleted by the change) is only held to the
// ownership and task rules. taskParts limits where a task may write; nil
// means no task.
func CheckChanged(m *Map, s *Snapshot, files, taskParts []string) (findings, unknowns []Finding, err error) {
	if problem := s.HierarchyProblem(m.contract.Components); problem != "" {
		findings = append(findings, Finding{Kind: KindInvalidHierarchy, Reason: problem})
	}
	var code []string
	seen := map[string]bool{}
	for _, f := range files {
		f = clean(f)
		if _, adapter := Language(f); adapter && !seen[f] && s.isFile[f] && s.scope.InScope(f) {
			seen[f] = true
			code = append(code, f)
		}
	}
	sort.Strings(code)
	if len(code) > 0 && s.read == nil {
		return nil, nil, errNoReader
	}
	facts := map[string]*FileFacts{}
	if err := s.readSourceFacts(code, ExtractOptions{}, facts); err != nil {
		return nil, nil, err
	}
	allowed := func(owner string) bool {
		for _, p := range taskParts {
			if m.Contains(p, owner) {
				return true
			}
		}
		return false
	}
	sorted := append([]string(nil), files...)
	for i := range sorted {
		sorted[i] = clean(sorted[i])
	}
	sort.Strings(sorted)
	for i, f := range sorted {
		if i > 0 && sorted[i-1] == f {
			continue
		}
		owner := m.Owner(f)
		if owner == "" {
			findings = append(findings, Finding{Kind: KindUnowned, File: f})
			continue
		}
		if taskParts != nil && !allowed(owner) {
			findings = append(findings, Finding{Kind: KindOutsideTask, File: f, Part: owner, TaskParts: strings.Join(taskParts, ", ")})
		}
		language, adapter := Language(f)
		if language == "" || !s.isFile[f] || !s.scope.InScope(f) {
			continue
		}
		if !adapter {
			unknowns = append(unknowns, Finding{Kind: KindNoAdapter, File: f, Part: owner, Reason: language})
			continue
		}
		edges, undecided := m.fileFindings(s, f, owner, facts[f], nil)
		findings = append(findings, edges...)
		unknowns = append(unknowns, undecided...)
	}
	return findings, unknowns, nil
}

// OwnedFiles reports, for each of the given parts, whether it (or a part
// inside it) owns any file of the snapshot.
func (m *Map) OwnedFiles(s *Snapshot, parts []string) map[string]bool {
	want := map[string]bool{}
	for _, p := range parts {
		want[p] = true
	}
	out := map[string]bool{}
	for _, f := range s.files {
		owner := m.Owner(f)
		if owner == "" {
			continue
		}
		for _, x := range m.ancestors(owner) {
			if want[x] {
				out[x] = true
			}
		}
	}
	return out
}

// EmptiedParts reports the parts that lose their last in-scope source
// between two snapshots. Older compiled marks without a snapshot may also
// lack source counts. For those parts keep the deletion check on all files.
func (m *Map) EmptiedParts(before, after *Snapshot, deleted []string) []string {
	if !m.Exact() {
		return nil
	}
	wantSource, uncounted := map[string]bool{}, map[string]bool{}
	for _, v := range m.contract.Components {
		if v.Removed {
			continue
		}
		if v.SourceFiles > 0 {
			wantSource[v.ID] = true
		} else if m.contract.Compiled.Snapshot == "" {
			uncounted[v.ID] = true
		}
	}
	var emptied []string
	if len(wantSource) > 0 {
		for _, f := range after.sources {
			delete(wantSource, m.Owner(f))
		}
		for _, f := range before.sources {
			if owner := m.Owner(f); wantSource[owner] {
				emptied = append(emptied, owner)
				delete(wantSource, owner)
			}
		}
	}
	if len(uncounted) > 0 && len(deleted) > 0 {
		var suspects []string
		for _, f := range deleted {
			for _, owner := range m.ancestors(m.Owner(f)) {
				if uncounted[owner] {
					suspects = append(suspects, owner)
					delete(uncounted, owner)
				}
			}
		}
		if len(suspects) > 0 {
			left := m.OwnedFiles(after, suspects)
			for _, part := range suspects {
				if !left[part] {
					emptied = append(emptied, part)
				}
			}
		}
	}
	sort.Strings(emptied)
	return emptied
}

// incompleteDependencyEvidence identifies the owners for whom a missing
// observed use is insufficient evidence to drop a dependency.
func (x *Extraction) incompleteDependencyEvidence(m *Map) map[string]bool {
	incomplete := map[string]bool{}
	for _, f := range x.snap.sources {
		owner := m.Owner(f)
		if owner == "" || incomplete[owner] {
			continue
		}
		facts := x.Files[f]
		if facts == nil || !facts.Read || facts.Problem != nil {
			incomplete[owner] = true
			continue
		}
		for _, site := range facts.Imports {
			switch site.Unknown {
			case "", ReasonMissingTarget, ReasonModuleMismatch:
				// Resolution proved that an explicitly named target is
				// absent or unusable. It cannot supply a dependency in
				// this tree, though the unresolved import still counts.
			default:
				incomplete[owner] = true
			}
		}
	}
	return incomplete
}

// CheckExtraction compares one extraction with a compiled contract under
// the exact rules: every in-scope source file has an owner, every use of
// another part is declared, every declared path matches a file, every
// active part has a file, and every source anchor resolves. What cannot be
// decided is listed as unknown, one entry per import site.
func CheckExtraction(c projectcontext.Contract, x *Extraction) (Report, error) {
	s := x.snap
	r := Report{Commit: s.commit, Contract: fmt.Sprintf("%s rev %d", c.ID, c.Revision), Snapshot: s.digest, Findings: []Finding{}, Unknown: []Finding{}, UnknownCounts: map[string]int{}, Languages: map[string]LanguageCount{}, UnimplementedParts: []string{}}
	m := NewMap(c)
	if problem := s.HierarchyProblem(c.Components); problem != "" {
		r.Findings = append(r.Findings, Finding{Kind: KindInvalidHierarchy, Reason: problem})
	}
	for _, tie := range m.Ties() {
		r.Findings = append(r.Findings, Finding{Kind: KindOwnershipTie, File: tie.Path, Reason: tie.String()})
	}
	used := map[string]bool{}
	incomplete := x.incompleteDependencyEvidence(m)
	// observed are the uses the code has; sources counts the source files
	// each part owns, as the compile step counts them.
	observed, sources := map[Pair]bool{}, map[string]int{}
	type exclusion struct {
		count  int
		sample string
	}
	excluded := map[string]exclusion{}
	for _, f := range s.files {
		r.Files++
		owner := m.Owner(f)
		if owner != "" {
			for _, x := range m.ancestors(owner) {
				used[x] = true
			}
		}
		language, adapter := Language(f)
		reason := s.scope.Excluded(f)
		if why := s.unavailable[f]; why != "" && (owner == "" || !adapter || reason != "") {
			r.Unknown = append(r.Unknown, Finding{Kind: KindUnread, File: f, Part: owner, Reason: why})
		}
		if language == "" || reason != "" {
			if language != "" {
				r.SkippedSource++
				if len(r.SkippedSourceSample) < 12 {
					r.SkippedSourceSample = append(r.SkippedSourceSample, f)
				}
				item := excluded[reason]
				if item.count == 0 {
					item.sample = f
				}
				item.count++
				excluded[reason] = item
			}
			if owner == "" {
				r.UnownedOther++
				if len(r.UnownedOtherSample) < 12 {
					r.UnownedOtherSample = append(r.UnownedOtherSample, f)
				}
			}
			continue
		}
		r.InScope++
		count := r.Languages[language]
		count.Files++
		count.Adapter = adapter
		if owner == "" {
			r.Languages[language] = count
			r.Findings = append(r.Findings, Finding{Kind: KindUnowned, File: f})
			continue
		}
		sources[owner]++
		if !adapter {
			r.Languages[language] = count
			r.Unknown = append(r.Unknown, Finding{Kind: KindNoAdapter, File: f, Part: owner, Reason: language})
			continue
		}
		facts := x.Files[f]
		if facts != nil && facts.Read {
			count.Checked++
			r.Checked++
		}
		r.Languages[language] = count
		edges, unknowns := m.fileFindings(s, f, owner, facts, func(used string) { observed[Pair{owner, used}] = true })
		r.Edges = append(r.Edges, edges...)
		r.Unknown = append(r.Unknown, unknowns...)
		if facts != nil && facts.Note != "" {
			r.Notes = append(r.Notes, Finding{Kind: "note", File: f, Part: owner, Reason: facts.Note})
		}
	}
	var exclusions []string
	for reason := range excluded {
		exclusions = append(exclusions, reason)
	}
	sort.Strings(exclusions)
	for _, reason := range exclusions {
		item := excluded[reason]
		r.Notes = append(r.Notes, Finding{Kind: KindExcludedSource, File: item.sample, Reason: fmt.Sprintf("%d source file(s) excluded by %s", item.count, reason)})
	}
	r.Findings = append(r.Findings, r.Edges...)
	for _, v := range c.Components {
		if v.Removed {
			continue
		}
		// A dependency the accepted architecture declares and no import
		// uses any more is out of date, not wrong: it goes to the sync list.
		for _, d := range v.Dependencies {
			if !observed[Pair{v.ID, d}] && !incomplete[v.ID] {
				r.Sync = append(r.Sync, Finding{Kind: KindUnusedDependency, Part: v.ID, Uses: d})
			}
		}
		// A part that had source files when it was accepted and has none
		// now was emptied, whatever other file is still there.
		if v.SourceFiles > 0 && sources[v.ID] == 0 {
			r.Findings = append(r.Findings, Finding{Kind: KindEmptiedPart, Part: v.ID, Reason: fmt.Sprintf("it had %d source file(s) when the architecture was accepted", v.SourceFiles)})
			continue
		}
		if !used[v.ID] {
			r.UnimplementedParts = append(r.UnimplementedParts, v.ID)
			r.Unknown = append(r.Unknown, Finding{Kind: KindUnimplemented, Part: v.ID})
			continue
		}
		// A part that has files and also names a place where nothing is:
		// that place is not built yet, or the path is mistyped. Either way
		// nothing there can be checked.
		for _, p := range v.Paths {
			if !s.pathMatches(p) {
				r.Unknown = append(r.Unknown, Finding{Kind: KindMissingPath, Part: v.ID, File: p})
			}
		}
	}
	if s.read != nil {
		// A lifecycle's source is held like a source anchor: the file or
		// the symbol it names must still be there.
		cited := s.unresolvedAnchors(c.SourceAnchors)
		for _, l := range c.Logic {
			if s.anchorNeedsCheck(l.Source, false) {
				cited = append(cited, l.Source)
			}
		}
		anchors, err := checkAnchors(cited, s.files, s.readAnchorFiles, true)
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
	}
	for _, a := range markedForReview(c) {
		r.Unknown = append(r.Unknown, Finding{Kind: KindUnverifiedAnchor, File: a, Reason: "marked for review"})
	}
	for _, f := range r.Unknown {
		r.UnknownCounts[f.Kind]++
	}
	r.Status = StatusOf(r.Findings, r.Unknown)
	r.Grouping = m.grouping(x)
	return r, nil
}

// pathMatches reports whether a component path names something of the
// tree: a file, a directory, or a direct-files selector whose directory
// holds a file.
func (s *Snapshot) pathMatches(p string) bool {
	p = clean(p)
	if dir, selector := projectcontext.DirectFiles(p); selector {
		return s.hasDirectFile(dir)
	}
	return s.isFile[p] || s.isDir[p]
}

// HierarchyProblem checks component containment against the tree's entries.
func (s *Snapshot) HierarchyProblem(components []projectcontext.Component) string {
	return projectcontext.HierarchyProblemInTree(components, func(p string) bool {
		return s.isDir[p] || s.modes[p] == modeSubmodule
	})
}

// hasDirectFile reports whether a directory holds a file directly.
func (s *Snapshot) hasDirectFile(dir string) bool {
	prefix := dir + "/"
	if dir == "." {
		prefix = ""
	}
	// files are sorted, so the directory's entries are contiguous.
	i := sort.SearchStrings(s.files, prefix)
	for ; i < len(s.files) && strings.HasPrefix(s.files[i], prefix); i++ {
		if path.Dir(s.files[i]) == dir {
			return true
		}
	}
	return false
}

// Admission is what Marshal found when it held a submitted contract to the
// exact ownership rules.
type Admission struct {
	// Hierarchy is why a part cannot be nested under its declared parent.
	Hierarchy string
	// Ties are paths two active parts both name. They are refused.
	Ties []Tie
	// Unowned are in-scope source files no active part owns. They are
	// refused.
	Unowned []string
	// MissingPaths are declared paths that match no file ("part: path"):
	// code that is planned and not written yet, or a mistyped path. They
	// are reported, never refused.
	MissingPaths []string
	// References are source anchors, lifecycle sources and paths quoted
	// in the text that do not resolve in the tree. They are refused, each
	// by name.
	References []string
}

// Problems states every reason the contract is refused, or nil.
func (a Admission) Problems() []string {
	var out []string
	if a.Hierarchy != "" {
		out = append(out, a.Hierarchy)
	}
	for _, t := range a.Ties {
		out = append(out, t.String()+"; give the path to exactly one of them")
	}
	if len(a.Unowned) > 0 {
		show := a.Unowned
		more := ""
		if len(show) > 8 {
			more = fmt.Sprintf(" and %d more", len(show)-8)
			show = show[:8]
		}
		out = append(out, fmt.Sprintf("%d source file(s) belong to no part: %s%s; add component paths covering %s", len(a.Unowned), strings.Join(show, ", "), more, strings.Join(coverageHints(a.Unowned), ", ")))
	}
	show := a.References
	if len(show) > 12 {
		show = append(show[:12:12], fmt.Sprintf("and %d more references that do not resolve", len(a.References)-12))
	}
	return append(out, show...)
}

// coverageHints names, for unowned files, paths that would cover them: the
// file itself for a file in the repository root, else its top directory (or
// the first two directories, where the first is only a container).
func coverageHints(files []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		pieces := strings.Split(f, "/")
		hint := pieces[0]
		if len(pieces) > 2 && (hint == "internal" || hint == "cmd" || hint == "pkg" || hint == "src" || hint == "packages" || hint == "apps" || hint == "lib") {
			hint += "/" + pieces[1]
		}
		if !seen[hint] {
			seen[hint] = true
			out = append(out, hint)
		}
	}
	sort.Strings(out)
	if len(out) > 12 {
		out = append(out[:12], "…")
	}
	return out
}

// Admit holds a contract to the exact ownership rules against a snapshot:
// no path named by two active parts and every in-scope source file owned.
// It also lists the declared paths that match no file.
func Admit(c projectcontext.Contract, s *Snapshot) Admission {
	marked := c
	if marked.Compiled == nil {
		marked.Compiled = &projectcontext.Compiled{Engine: EngineVersion}
	}
	m := NewMap(marked)
	a := Admission{
		Hierarchy: s.HierarchyProblem(c.Components),
		Ties:      m.Ties(),
	}
	for _, v := range c.Components {
		if v.Removed {
			continue
		}
		for _, p := range v.Paths {
			if !s.pathMatches(p) {
				a.MissingPaths = append(a.MissingPaths, v.ID+": "+p)
			}
		}
	}
	sort.Strings(a.MissingPaths)
	for _, f := range s.sources {
		if m.Owner(f) == "" {
			a.Unowned = append(a.Unowned, f)
		}
	}
	references, err := s.anchorProblems(c)
	if err != nil {
		references = []string{"the source anchors could not be read: " + err.Error()}
	}
	a.References = references
	return a
}
