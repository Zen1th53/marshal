package archconform

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// SyncOptions are the owner's choices for one generated revision.
type SyncOptions struct {
	// Allow are new uses the owner allows in this revision: they become
	// dependencies. Every other new use is left undeclared, so the check
	// keeps naming it until the code changes.
	Allow []Pair
}

// CountChange is a part whose number of source files changed.
type CountChange struct {
	Part string `json:"part"`
	Was  int    `json:"was"`
	Now  int    `json:"now"`
}

// ProposedPart is a part a generated revision adds for source no part owns.
type ProposedPart struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Files int    `json:"files"`
}

// Sync is the next revision of an accepted architecture, written by
// Marshal from one snapshot of the code, and what it changes.
type Sync struct {
	// Contract is the next revision. Grouping, names and every text are
	// the accepted ones; dependencies, import connections, source-file
	// counts and the snapshot mark are written from the code.
	Contract projectcontext.Contract
	// Changed is false when the accepted architecture already says what
	// the code does: there is nothing to accept.
	Changed bool
	// Adopted is set when the accepted architecture was legacy: this
	// revision makes it compiled.
	Adopted bool
	// Dropped are accepted dependencies no import uses any more. An
	// adoption lists none: it replaces what the legacy architecture
	// allowed between areas with the exact pairs the code has.
	Dropped []Pair
	// Built are planned dependencies the code now has.
	Built []Pair
	// NewUses are uses the accepted architecture does not allow, each with
	// its import sites. Marshal never decides whether one is right: it is
	// left out of the revision unless the owner allows it.
	NewUses []PairSites
	// Allowed are the new uses the owner allowed in this revision.
	Allowed []Pair
	// Counts are the parts whose number of source files changed.
	Counts []CountChange
	// Removed are parts that had source files and own none now: they are
	// marked removed.
	Removed []string
	// DroppedPaths are declared paths ("part: path") that match no file
	// any more, in a part that still has another path.
	DroppedPaths []string
	// Proposed are parts added for source no part owns, one per directory.
	Proposed []ProposedPart
	// NeedsReview are sentences whose code is gone: a source anchor or a
	// lifecycle source that no longer resolves is marked NeedsReview, a
	// path quoted in a text loses its quotes, and a lifecycle of a removed
	// part leaves with it.
	NeedsReview []string
	// Admission is what submit says about the revision; Report is its
	// check at the same snapshot.
	Admission Admission
	Report    Report
	// Bytes is the size of the revision as JSON.
	Bytes int
}

// SyncRevision writes the next revision of an accepted architecture from
// the tree. It keeps the accepted grouping, names and text; writes the
// dependencies and source-file counts the code has; drops dependencies no
// import uses; marks a sentence whose anchor is gone; removes a part whose
// source is gone; and adds a part at the directory of source no part owns.
// It never decides whether a new use is right: one the accepted
// architecture does not allow is listed with its import sites and left out
// unless opt allows it. It runs no model and no project code, and the same
// input always gives the same revision. For a legacy architecture the
// result is the revision that makes it compiled.
func SyncRevision(accepted projectcontext.Contract, t Tree, opt SyncOptions) (Sync, error) {
	x, err := Extract(t, ExtractOptions{Names: true})
	if err != nil {
		return Sync{}, err
	}
	return SyncExtraction(accepted, x, opt)
}

// SyncExtraction is SyncRevision over an extraction already made.
func SyncExtraction(accepted projectcontext.Contract, x *Extraction, opt SyncOptions) (Sync, error) {
	s := x.snap
	out := Sync{Adopted: accepted.Compiled == nil}
	next := accepted
	next.Components = make([]projectcontext.Component, len(accepted.Components))
	for i, v := range accepted.Components {
		v.Paths = append([]string(nil), v.Paths...)
		next.Components[i] = v
	}
	next.SourceAnchors = append([]string(nil), accepted.SourceAnchors...)
	next.Logic = append([]projectcontext.Lifecycle(nil), accepted.Logic...)
	next.Invariants = append([]string(nil), accepted.Invariants...)
	next.ProhibitedChanges = append([]string(nil), accepted.ProhibitedChanges...)
	next.Connections = append([]projectcontext.Connection(nil), accepted.Connections...)
	next.Revision = accepted.Revision + 1
	if digest, err := accepted.CanonicalDigest(); err == nil {
		next.SupersedesDigest = digest
	}

	// A legacy architecture may name a path in two parts; a compiled one
	// may not. The first part to name it keeps it, as the compile step
	// reads it, provided the other keeps its paths around its children.
	if out.Adopted {
		for _, tie := range NewMap(marked(next, s)).Ties() {
			if v := syncPart(&next, tie.Second); v != nil &&
				s.syncKeepPaths(v, without(v.Paths, tie.Path), next.Components) {
				out.DroppedPaths = append(out.DroppedPaths, tie.Second+": "+tie.Path)
			}
		}
	}

	// A part that had source when it was accepted and has none now is
	// removed, unless a part inside it is still there.
	counts := func() map[string]int {
		m, n := NewMap(marked(next, s)), map[string]int{}
		for _, f := range s.sources {
			n[m.Owner(f)]++
		}
		return n
	}
	for changed := true; changed; {
		changed = false
		now := counts()
		for i := range next.Components {
			v := &next.Components[i]
			if v.Removed || v.SourceFiles == 0 || now[v.ID] > 0 || syncHasActiveChild(next, v.ID) {
				continue
			}
			v.Removed, changed = true, true
			out.Removed = append(out.Removed, v.ID)
		}
	}
	sort.Strings(out.Removed)
	removed := map[string]bool{}
	for _, id := range out.Removed {
		removed[id] = true
	}

	// A declared path that matches no file any more leaves a part that had
	// source and keeps another path. A part that never had source is a
	// plan: its paths stay.
	for i := range next.Components {
		v := &next.Components[i]
		if v.Removed || v.SourceFiles == 0 {
			continue
		}
		var live, dead []string
		for _, p := range v.Paths {
			if s.pathMatches(p) {
				live = append(live, p)
			} else {
				dead = append(dead, p)
			}
		}
		if len(dead) > 0 && len(live) > 0 && s.syncKeepPaths(v, live, next.Components) {
			for _, p := range dead {
				out.DroppedPaths = append(out.DroppedPaths, v.ID+": "+p)
			}
		}
	}
	sort.Strings(out.DroppedPaths)

	out.Proposed = syncPropose(&next, s)

	// Sentences whose code is gone.
	if s.read != nil {
		for i, a := range next.SourceAnchors {
			marked, why, err := s.reviewMark(a, true)
			if err != nil {
				return out, err
			}
			if why != "" {
				next.SourceAnchors[i] = marked
				out.NeedsReview = append(out.NeedsReview, fmt.Sprintf("source anchor %q: %s", a, why))
			}
		}
		var logic []projectcontext.Lifecycle
		for _, l := range next.Logic {
			if removed[l.Component] {
				out.NeedsReview = append(out.NeedsReview, fmt.Sprintf("lifecycle %s belonged to the removed part %s and leaves with it", l.ID, l.Component))
				continue
			}
			marked, why, err := s.reviewMark(l.Source, false)
			if err != nil {
				return out, err
			}
			if why != "" {
				out.NeedsReview = append(out.NeedsReview, fmt.Sprintf("source of lifecycle %s %q: %s", l.ID, l.Source, why))
				l.Source = marked
			}
			logic = append(logic, l)
		}
		next.Logic = logic
	}
	unquote := func(where string, text *string) {
		for _, q := range s.quoted(*text) {
			if s.isFile[q[1]] || s.isDir[q[1]] || s.planned(next, q[1]) {
				continue
			}
			*text = strings.ReplaceAll(*text, "`"+q[0]+"`", q[0])
			out.NeedsReview = append(out.NeedsReview, fmt.Sprintf("%s names %s, which is not in the project any more", where, q[1]))
		}
	}
	unquote("the purpose", &next.Purpose)
	for i := range next.Components {
		if !next.Components[i].Removed {
			unquote("the responsibility of "+next.Components[i].ID, &next.Components[i].Responsibility)
		}
	}
	for i := range next.Invariants {
		unquote("an invariant", &next.Invariants[i])
	}
	for i := range next.ProhibitedChanges {
		unquote("a prohibited change", &next.ProhibitedChanges[i])
	}
	for i := range next.Connections {
		if next.Connections[i].Kind != projectcontext.ConnectionImport {
			unquote(fmt.Sprintf("the connection %s -> %s", next.Connections[i].From, next.Connections[i].To), &next.Connections[i].Carries)
		}
	}
	for i := range next.Logic {
		l := &next.Logic[i]
		l.Steps = append([]projectcontext.LifecycleStep(nil), l.Steps...)
		l.Transitions = append([]projectcontext.LifecycleEdge(nil), l.Transitions...)
		for j := range l.Steps {
			unquote("lifecycle "+l.ID, &l.Steps[j].Label)
		}
		for j := range l.Transitions {
			unquote("lifecycle "+l.ID, &l.Transitions[j].Guard)
		}
	}

	// Dependencies: what the accepted architecture allowed and the code
	// still has, and what the owner allows now. Nothing else is written.
	before := NewMap(accepted)
	was := map[string]bool{}
	for _, v := range accepted.Components {
		was[v.ID] = !v.Removed
	}
	owner := map[Pair]bool{}
	for _, p := range opt.Allow {
		owner[p] = true
	}
	compilation, err := compileAllowed(next, x, func(p Pair) bool {
		if was[p.From] && was[p.To] && (before.Legacy() || before.Allowed(p.From, p.To)) {
			return true
		}
		if owner[p] {
			out.Allowed = append(out.Allowed, p)
			return true
		}
		return false
	})
	if err != nil {
		return out, err
	}
	sortPairs(out.Allowed)
	out.Contract, out.Built, out.Bytes = compilation.Contract, compilation.Built, compilation.Bytes
	withheld := map[Pair]bool{}
	for _, p := range compilation.Withheld {
		withheld[p] = true
	}
	for _, use := range UseSites(out.Contract, x) {
		if withheld[use.Pair] {
			out.NewUses = append(out.NewUses, use)
		}
	}
	// What the accepted architecture declared and the revision does not.
	declared := map[Pair]bool{}
	for _, v := range out.Contract.Components {
		for _, d := range v.Dependencies {
			declared[Pair{v.ID, d}] = true
		}
	}
	oldCount := map[string]int{}
	for _, v := range accepted.Components {
		if v.Removed {
			continue
		}
		oldCount[v.ID] = v.SourceFiles
		if out.Adopted {
			// A legacy dependency allowed whole areas; the revision
			// declares the exact pairs instead, which is not a drop.
			continue
		}
		for _, d := range v.Dependencies {
			if p := (Pair{v.ID, d}); !declared[p] && !removed[p.From] && !removed[p.To] {
				out.Dropped = append(out.Dropped, p)
			}
		}
	}
	sortPairs(out.Dropped)
	if !out.Adopted {
		for _, v := range out.Contract.Components {
			if old, known := oldCount[v.ID]; known && !v.Removed && old != v.SourceFiles {
				out.Counts = append(out.Counts, CountChange{Part: v.ID, Was: old, Now: v.SourceFiles})
			}
		}
	}
	out.Changed = out.Adopted || len(out.Dropped)+len(out.Built)+len(out.Allowed)+len(out.Counts)+len(out.Removed)+len(out.DroppedPaths)+len(out.Proposed)+len(out.NeedsReview) > 0
	out.Contract.RevisionReason = out.reason()
	raw, err := json.Marshal(out.Contract)
	if err != nil {
		return out, err
	}
	out.Bytes = len(raw)
	out.Admission = Admit(out.Contract, s)
	out.Report, err = CheckExtraction(out.Contract, x)
	return out, err
}

// reason is the revision reason Marshal writes: what this revision changes,
// counted.
func (r Sync) reason() string {
	var parts []string
	count := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	if r.Adopted {
		parts = append(parts, "the architecture is held to the exact rules from now on, with the dependencies the code has")
	}
	count(len(r.Dropped), "dependency no import uses any more is dropped", "dependencies no import uses any more are dropped")
	count(len(r.Built), "planned dependency is built", "planned dependencies are built")
	count(len(r.Allowed), "new dependency is allowed by the owner", "new dependencies are allowed by the owner")
	count(len(r.Removed), "part with no source left is removed", "parts with no source left are removed")
	count(len(r.DroppedPaths), "path that matches no file is dropped", "paths that match no file are dropped")
	count(len(r.Proposed), "part is added for source no part owned", "parts are added for source no part owned")
	count(len(r.Counts), "part has a new source-file count", "parts have a new source-file count")
	count(len(r.NeedsReview), "sentence needs review", "sentences need review")
	if len(parts) == 0 {
		return "Marshal wrote this revision from the code: nothing changed"
	}
	return "Marshal wrote this revision from the code: " + strings.Join(parts, "; ")
}

// syncKeepPaths applies a removal only when the part still has a path and
// every child remains inside its parent. An adoption that must keep a shared
// path retains its ownership conflict for admission and the check to report.
func (s *Snapshot) syncKeepPaths(part *projectcontext.Component, kept []string, components []projectcontext.Component) bool {
	if len(kept) == 0 || len(kept) == len(part.Paths) {
		return false
	}
	old := part.Paths
	part.Paths = kept
	if s.HierarchyProblem(components) != "" {
		part.Paths = old
		return false
	}
	return true
}

func syncPart(c *projectcontext.Contract, id string) *projectcontext.Component {
	for i := range c.Components {
		if c.Components[i].ID == id {
			return &c.Components[i]
		}
	}
	return nil
}

func syncHasActiveChild(c projectcontext.Contract, id string) bool {
	for _, v := range c.Components {
		if v.Parent == id && !v.Removed {
			return true
		}
	}
	return false
}

func without(list []string, item string) []string {
	var out []string
	for _, v := range list {
		if v != item {
			out = append(out, v)
		}
	}
	return out
}

// syncPropose adds one part per directory for the source no active part
// owns. The part sits at the highest directory that holds no path of
// another part, so it takes nothing a part already owns; where the
// directory of the file itself holds such a path, it takes the files
// directly in it.
func syncPropose(next *projectcontext.Contract, s *Snapshot) []ProposedPart {
	m := NewMap(marked(*next, s))
	var unowned []string
	for _, f := range s.sources {
		if m.Owner(f) == "" {
			unowned = append(unowned, f)
		}
	}
	if len(unowned) == 0 {
		return nil
	}
	// declaredBelow reports whether an active part names dir or a path
	// under it.
	declaredBelow := func(dir string) bool {
		for _, v := range next.Components {
			if v.Removed {
				continue
			}
			for _, p := range v.Paths {
				if d, ok := projectcontext.DirectFiles(p); ok {
					p = d
				}
				if dir == "." || p == dir || strings.HasPrefix(p, dir+"/") {
					return true
				}
			}
		}
		return false
	}
	files, languages := map[string]int{}, map[string]map[string]int{}
	for _, f := range unowned {
		dir := path.Dir(f)
		place := dir + "/*"
		if dir == "." {
			place = "*"
		} else if !declaredBelow(dir) {
			place = dir
			for up := path.Dir(place); up != "." && !declaredBelow(up); up = path.Dir(up) {
				place = up
			}
		}
		files[place]++
		if languages[place] == nil {
			languages[place] = map[string]int{}
		}
		language, _ := Language(f)
		languages[place][language]++
	}
	places := make([]string, 0, len(files))
	for p := range files {
		places = append(places, p)
	}
	sort.Strings(places)
	used := map[string]bool{}
	for _, v := range next.Components {
		used[v.ID] = true
	}
	var out []ProposedPart
	for _, place := range places {
		id := skeletonID(place)
		for n := 2; used[id]; n++ {
			id = fmt.Sprintf("%s-%d", skeletonID(place), n)
		}
		used[id] = true
		where := "in " + place
		if dir, ok := projectcontext.DirectFiles(place); ok {
			where = "directly in " + dir
			if dir == "." {
				where = "at the top of the project"
			}
		}
		next.Components = append(next.Components, projectcontext.Component{ID: id, Responsibility: skeletonText(where, files[place], languages[place]), Paths: []string{place}})
		out = append(out, ProposedPart{ID: id, Path: place, Files: files[place]})
	}
	return out
}

// reviewMark marks an anchor or a lifecycle source that no longer resolves
// and says why. An anchor that resolves, or is marked already, comes back
// with no reason.
func (s *Snapshot) reviewMark(anchor string, allowDirectory bool) (marked, why string, err error) {
	if !s.anchorNeedsCheck(anchor, allowDirectory) {
		return anchor, "", nil
	}
	findings, err := checkAnchors([]string{anchor}, s.files, s.readAnchorFiles, true)
	if err != nil {
		return anchor, "", err
	}
	for _, f := range findings {
		switch f.Kind {
		case KindMissingAnchor, KindUnread:
			why = f.Reason
		case KindUnverifiedAnchor:
			why = "it names no path"
			if f.Reason != "" {
				why = f.Reason
			}
		}
	}
	if why == "" {
		return anchor, "", nil
	}
	return NeedsReview + anchor + " (" + why + ")", why, nil
}
