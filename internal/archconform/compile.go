package archconform

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// ErrTooLarge reports a compiled contract over the submission cap.
var ErrTooLarge = errors.New("the compiled architecture is too large")

// ImportProtocol is the protocol of a connection Marshal extracted from the
// code's imports.
const ImportProtocol = "import"

// Pair is one part using another.
type Pair struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (p Pair) String() string { return p.From + " -> " + p.To }

// Compilation is a contract whose structural facts Marshal wrote from one
// snapshot, and how they differ from what the draft typed.
type Compilation struct {
	// Contract is the draft with its dependencies, import connections,
	// source-file counts and compiled mark written by Marshal. Grouping,
	// names and every text are the draft's own.
	Contract projectcontext.Contract
	// Added are dependencies the code has and the draft did not type.
	Added []Pair
	// Dropped are dependencies the draft typed with no import behind them.
	Dropped []Pair
	// Built are planned dependencies the code now has: they became
	// dependencies.
	Built []Pair
	// Planned are the planned dependencies kept: uses stated as planned
	// that the code does not have yet.
	Planned []Pair
	// Dependencies is how many dependencies the compiled contract declares.
	Dependencies int
	// Admission is what the exact ownership rules say about the grouping.
	// A grouping with a problem there is compiled all the same (the first
	// part to name a path owns it), so every refusal can be shown at once;
	// it must not be admitted.
	Admission Admission
	// Report is the check of the compiled contract at the same snapshot.
	// It never holds an undeclared dependency; a failure it does hold (a
	// source file no part owns, an anchor that does not resolve) is the
	// draft's own.
	Report Report
	// Bytes is the size of the compiled contract as JSON.
	Bytes int
	// Withheld are uses the code has that were left out of a generated
	// revision, because nobody allowed them. The check names each one.
	Withheld []Pair
}

// Compile fills a draft's structural facts from the tree: every part's
// dependencies as the exact set of observed uses between parts, one import
// connection per use, the source-file count of every part, and the mark
// that names the snapshot. A dependency or import connection the draft
// typed is replaced; a connection the draft states is kept as a runtime
// connection, which needs no dependency; a planned dependency is kept while
// the code does not have it. It runs no model and no project code, and the
// same draft over the same tree always compiles the same.
func Compile(c projectcontext.Contract, t Tree) (Compilation, error) {
	x, err := Extract(t, ExtractOptions{Names: true})
	if err != nil {
		return Compilation{}, err
	}
	return CompileExtraction(c, x)
}

// use is what the code of one part takes from another.
type use struct {
	names   map[string]int
	targets map[string]int
}

// Uses is every use of another part the extraction holds under a contract's
// grouping, whatever the contract declares. The check and the compile step
// both read uses through the same routine, so they cannot disagree.
func Uses(c projectcontext.Contract, x *Extraction) []Pair {
	pairs := map[Pair]*use{}
	collectUses(NewMap(marked(c, x.snap)), x, pairs, nil)
	return sortedPairs(pairs)
}

// marked is c as a compiled contract of the snapshot.
func marked(c projectcontext.Contract, s *Snapshot) projectcontext.Contract {
	c.ExplicitDependencies = true
	c.Compiled = &projectcontext.Compiled{Engine: EngineVersion, Snapshot: s.digest}
	return c
}

func collectUses(m *Map, x *Extraction, uses map[Pair]*use, counts map[string]int) {
	s := x.snap
	for _, f := range s.sources {
		owner := m.Owner(f)
		if owner == "" {
			continue
		}
		if counts != nil {
			counts[owner]++
		}
		m.fileUses(s, owner, x.Files[f], func(site Import, used string) {
			p := Pair{owner, used}
			u := uses[p]
			if u == nil {
				u = &use{names: map[string]int{}, targets: map[string]int{}}
				uses[p] = u
			}
			if target := site.Target + site.Package; target != "" {
				u.targets[target]++
			}
			for _, name := range site.Names {
				u.names[name]++
			}
		})
	}
}

func sortedPairs[V any](set map[Pair]V) []Pair {
	pairs := make([]Pair, 0, len(set))
	for p := range set {
		pairs = append(pairs, p)
	}
	sortPairs(pairs)
	return pairs
}

// CompileExtraction is Compile over an extraction already made.
func CompileExtraction(c projectcontext.Contract, x *Extraction) (Compilation, error) {
	result, err := compileFacts(c, x)
	if err != nil {
		return result, err
	}
	result.Admission = Admit(result.Contract, x.snap)
	report, err := CheckExtraction(result.Contract, x)
	if err != nil {
		return result, err
	}
	// The compiled contract declares exactly the uses the same extraction
	// holds, so the check of it can never find an undeclared one.
	if len(report.Edges) > 0 {
		return result, fmt.Errorf("archconform: the compiled contract does not declare a use the check finds (%s)", report.Edges[0])
	}
	result.Report = report
	return result, nil
}

// compileFacts writes the structural facts into a draft and measures the
// result. It is the whole of a compilation but the admission and the check
// of the compiled contract, so a caller that compiles many groupings of one
// extraction measures each of them exactly and checks the one it keeps.
func compileFacts(c projectcontext.Contract, x *Extraction) (Compilation, error) {
	return compileAllowed(c, x, nil)
}

// compileAllowed is compileFacts that writes a use only when allow says so.
// A use it leaves out is listed in Withheld and stays undeclared, so the
// check names it. A nil allow writes every use.
func compileAllowed(c projectcontext.Contract, x *Extraction, allow func(Pair) bool) (Compilation, error) {
	s := x.snap
	out := marked(c, s)
	out.Components = append([]projectcontext.Component(nil), c.Components...)
	active := map[string]bool{}
	for _, v := range c.Components {
		if !v.Removed {
			active[v.ID] = true
		}
	}
	m := NewMap(out)
	uses, counts := map[Pair]*use{}, map[string]int{}
	collectUses(m, x, uses, counts)

	// What the draft typed, against what the code has. The first compile
	// of a draft reads its typed dependencies; compiling a compiled
	// contract again reads the same lists and finds nothing to change.
	typed, planned := map[Pair]bool{}, map[Pair]bool{}
	for _, v := range c.Components {
		if v.Removed {
			continue
		}
		for _, d := range v.Dependencies {
			typed[Pair{v.ID, d}] = true
		}
		for _, d := range v.PlannedDependencies {
			planned[Pair{v.ID, d}] = true
		}
	}
	var withheld []Pair
	if allow != nil {
		for p := range uses {
			if !allow(p) {
				withheld = append(withheld, p)
				delete(uses, p)
			}
		}
		sortPairs(withheld)
	}
	// A previous compiled dependency, or one in the accepted architecture
	// being synced, needs positive evidence before it can be dropped.
	retained := map[Pair]bool{}
	if allow != nil || (c.Compiled != nil && c.Compiled.Snapshot != "") {
		incomplete := x.incompleteDependencyEvidence(m)
		for p := range typed {
			if uses[p] == nil && incomplete[p.From] && active[p.To] &&
				p.From != p.To && !m.Contains(p.From, p.To) && !m.Contains(p.To, p.From) {
				retained[p] = true
			}
		}
	}
	result := Compilation{Dependencies: len(uses) + len(retained), Withheld: withheld}
	for p := range uses {
		switch {
		case planned[p]:
			result.Built = append(result.Built, p)
		case !typed[p]:
			result.Added = append(result.Added, p)
		}
	}
	for p := range typed {
		if uses[p] == nil && !planned[p] && !retained[p] {
			result.Dropped = append(result.Dropped, p)
		}
	}
	sortPairs(result.Added)
	sortPairs(result.Dropped)
	sortPairs(result.Built)

	observed, kept := map[string][]string{}, map[string][]string{}
	for p := range uses {
		observed[p.From] = append(observed[p.From], p.To)
	}
	for p := range retained {
		observed[p.From] = append(observed[p.From], p.To)
	}
	for p := range planned {
		// A planned use stays planned while the code does not have it, and
		// only between two separate active parts: a part and the parts
		// inside it are one area.
		if uses[p] != nil || retained[p] || !active[p.To] || p.From == p.To || m.Contains(p.From, p.To) || m.Contains(p.To, p.From) {
			continue
		}
		kept[p.From] = append(kept[p.From], p.To)
		result.Planned = append(result.Planned, p)
	}
	sortPairs(result.Planned)
	for i, v := range out.Components {
		v.Dependencies, v.PlannedDependencies, v.SourceFiles = nil, nil, 0
		if !v.Removed {
			// A removed part owns nothing; what it used is history.
			v.Dependencies, v.PlannedDependencies, v.SourceFiles = observed[v.ID], kept[v.ID], counts[v.ID]
			sort.Strings(v.Dependencies)
			sort.Strings(v.PlannedDependencies)
		}
		out.Components[i] = v
	}

	// Connections: what the draft states stays, as a runtime connection;
	// every observed use gets one import connection written here.
	var connections []projectcontext.Connection
	for _, conn := range c.Connections {
		if conn.Kind == projectcontext.ConnectionImport {
			if retained[Pair{conn.From, conn.To}] {
				connections = append(connections, conn)
			}
			continue
		}
		// A connection of a removed part leaves with the part. One that
		// names an undeclared part is kept, so the refusal names it.
		if removedPart(c, conn.From) || removedPart(c, conn.To) {
			continue
		}
		conn.Kind = projectcontext.ConnectionRuntime
		connections = append(connections, conn)
	}
	for _, p := range sortedPairs(uses) {
		connections = append(connections, projectcontext.Connection{From: p.From, To: p.To, Carries: carries(uses[p]), Protocol: ImportProtocol, Kind: projectcontext.ConnectionImport})
	}
	sort.SliceStable(connections, func(i, j int) bool {
		a, b := connections[i], connections[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		return a.Kind < b.Kind
	})
	out.Connections = connections

	result.Contract = out
	raw, err := json.Marshal(out)
	if err != nil {
		return result, err
	}
	result.Bytes = len(raw)
	return result, nil
}

func removedPart(c projectcontext.Contract, id string) bool {
	for _, v := range c.Components {
		if v.ID == id {
			return v.Removed
		}
	}
	return false
}

// TooLarge refuses a compiled submission over the cap, asking for coarser
// parts: every dependency and import connection Marshal writes takes room.
func (r Compilation) TooLarge(bytes, limit int) error {
	if bytes <= limit {
		return nil
	}
	return fmt.Errorf("%w: with the %d dependencies and import connections Marshal extracted it is %d bytes, over the %d-byte cap; group the code into fewer, coarser parts", ErrTooLarge, r.Dependencies, bytes, limit)
}

func sortPairs(pairs []Pair) {
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].From != pairs[j].From {
			return pairs[i].From < pairs[j].From
		}
		return pairs[i].To < pairs[j].To
	})
}

const (
	// carriesNames bounds the imported names an import connection lists.
	carriesNames = 6
	// carriesTargets bounds the files or packages it lists when the import
	// statements name nothing.
	carriesTargets = 3
)

// carries says what one part takes from another: the imported names it uses
// most, or, when the statements name none, the files or packages it imports
// most.
func carries(u *use) string {
	pick := func(counts map[string]int, limit int) ([]string, int) {
		names := make([]string, 0, len(counts))
		for name := range counts {
			if strings.TrimSpace(name) != "" {
				names = append(names, name)
			}
		}
		sort.Slice(names, func(i, j int) bool {
			if counts[names[i]] != counts[names[j]] {
				return counts[names[i]] > counts[names[j]]
			}
			return names[i] < names[j]
		})
		more := 0
		if len(names) > limit {
			more = len(names) - limit
			names = names[:limit]
		}
		return names, more
	}
	names, more := pick(u.names, carriesNames)
	if len(names) == 0 {
		names, more = pick(u.targets, carriesTargets)
	}
	text := strings.Join(names, ", ")
	if more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	if text == "" {
		text = "imports"
	}
	return text
}

// SameFacts reports whether two compiled contracts hold the same structure:
// the same dependencies and the same source-file count in every part. If
// not, it says what differs in plain words. The snapshot digest and the
// imported names of a connection are not compared: any edit changes them,
// and neither changes what a part may use.
func SameFacts(accepted, now projectcontext.Contract) (bool, []string) {
	var differences []string
	facts := func(c projectcontext.Contract) (map[Pair]bool, map[string]int) {
		pairs, counts := map[Pair]bool{}, map[string]int{}
		for _, v := range c.Components {
			if v.Removed {
				continue
			}
			counts[v.ID] = v.SourceFiles
			for _, d := range v.Dependencies {
				pairs[Pair{v.ID, d}] = true
			}
		}
		return pairs, counts
	}
	oldPairs, oldCounts := facts(accepted)
	newPairs, newCounts := facts(now)
	for _, p := range sortedPairs(newPairs) {
		if !oldPairs[p] {
			differences = append(differences, fmt.Sprintf("the code now uses %s", p))
		}
	}
	for _, p := range sortedPairs(oldPairs) {
		if !newPairs[p] {
			differences = append(differences, fmt.Sprintf("the code no longer uses %s", p))
		}
	}
	parts := make([]string, 0, len(newCounts))
	for id := range newCounts {
		parts = append(parts, id)
	}
	sort.Strings(parts)
	for _, id := range parts {
		if oldCounts[id] != newCounts[id] {
			differences = append(differences, fmt.Sprintf("part %s has %d source file(s), not %d", id, newCounts[id], oldCounts[id]))
		}
	}
	return len(differences) == 0, differences
}
