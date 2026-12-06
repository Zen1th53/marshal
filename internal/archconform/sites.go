package archconform

import (
	"sort"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Site is one import behind a use of another part.
type Site struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Import string `json:"import"`
	// Constraint is the build constraint of the importing file, when the
	// import exists only in some builds.
	Constraint string `json:"constraint,omitempty"`
}

// PairSites is one use of another part with every import site behind it.
type PairSites struct {
	Pair
	Sites []Site `json:"sites"`
}

// UseSites lists every use of another part the extraction holds under a
// contract's grouping, with the import sites behind it, whatever the
// contract declares. It reads uses through the routine the check and the
// compile step read them through, so the three cannot disagree.
func UseSites(c projectcontext.Contract, x *Extraction) []PairSites {
	m, s := NewMap(marked(c, x.snap)), x.snap
	sites := map[Pair][]Site{}
	for _, f := range s.sources {
		owner := m.Owner(f)
		if owner == "" {
			continue
		}
		m.fileUses(s, owner, x.Files[f], func(site Import, used string) {
			p := Pair{owner, used}
			sites[p] = append(sites[p], Site{File: f, Line: site.Line, Import: site.Spec, Constraint: site.Constraint})
		})
	}
	out := make([]PairSites, 0, len(sites))
	for _, p := range sortedPairs(sites) {
		list := sites[p]
		sort.Slice(list, func(i, j int) bool {
			if list[i].File != list[j].File {
				return list[i].File < list[j].File
			}
			if list[i].Line != list[j].Line {
				return list[i].Line < list[j].Line
			}
			return list[i].Import < list[j].Import
		})
		out = append(out, PairSites{Pair: p, Sites: list})
	}
	return out
}
