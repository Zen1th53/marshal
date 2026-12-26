package work

import (
	"cmp"

	"github.com/Zen1th53/marshal/internal/work/advice"
)

// Advice is what earlier workers of this project suggest. It is only told: nothing
// here takes it over.
type Advice struct {
	Minutes    int    // for Rules.Minutes; 0 when there is nothing to suggest
	MinutesWhy string // what it goes by, or why there is none; never empty
	Engine     string // as in an order; empty when there is nothing to suggest
	EngineWhy  string // as MinutesWhy
}

// lately is how many of the last runs count.
const lately = 40

// Advice looks at the last runs of this project.
func (h *Head) Advice() (Advice, error) {
	runs, err := h.SavedRuns()
	if err != nil {
		return Advice{}, err
	}
	var all []advice.Past
	for _, r := range runs[:min(lately, len(runs))] {
		if r.State == Running || r.Brought || r.Branch == "" {
			continue
		}
		p := advice.Past{Engine: r.Ordered.Engine, Name: cmp.Or(r.Engine, r.Ordered.Engine), Took: r.Took, CutAt: r.CutAt, Whole: r.Through}
		// A repair says nothing about who repairs, a used-up limit or a missing sign-in
		// nothing about the engine's work, and a stop was the user's own.
		if r.From == "" && !r.AccountGone && r.Limit == nil && r.Button == nil {
			p.Decided = r.State == RunFailed || r.Through && (r.State == RunAccepted || r.State == RunDeclined || r.Next != "" || r.Empty)
			p.Good = p.Decided && r.State == RunAccepted && r.Next == ""
		}
		all = append(all, p)
	}
	var a Advice
	a.Minutes, a.MinutesWhy = advice.Limit(all, h.rules().Minutes)
	a.Engine, a.EngineWhy = advice.Engine(all)
	return a, nil
}
