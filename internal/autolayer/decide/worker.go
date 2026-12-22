package decide

import (
	"fmt"
	"slices"

	"github.com/Zen1th53/marshal/internal/store"
)

// Strength says whether a model may be chosen without the owner naming it. The
// zero value is not known, and such a model is not chosen.
type Strength uint8

const (
	StrengthUnknown Strength = iota
	Strong
	Weak // for advice only
)

// Model is one model the installed provider lists.
type Model struct {
	ID       string
	Strength Strength
	// InUse marks the model that the setting stands for, however it is written
	// there. No model is marked when the provider does not offer it.
	InUse bool
	// Default marks the model the provider uses by itself.
	Default bool
	// Efforts are the efforts the provider lists for the model. NameEffort is
	// the one its name carries, for a provider that has a model for each effort.
	Efforts    []string
	NameEffort string
	// Room reports whether the plan has room for this model.
	Room Reading[bool]
}

func (m Model) takes(effort string) bool {
	return effort != "" && (slices.Contains(m.Efforts, effort) || m.NameEffort == effort)
}

// Catalog is what one provider offers its workers.
type Catalog struct {
	SignedIn Reading[bool]
	// Models are in the provider's own order.
	Models Reading[[]Model]
}

const (
	// providerChoice is the value that leaves the choice to the provider.
	providerChoice = "none"

	// The log bounds a record. A longer name or list is counted, not repeated.
	maxRejected  = 12
	maxNameBytes = 200
)

// WorkerModel chooses the model of one provider's workers: the one in use if it
// is strong and has room, then the provider's default, then the first strong one
// it lists. A model of unknown strength is not chosen. The model of the Marshal
// chat plays no part.
func WorkerModel(s Setting, c Catalog) store.SettingDecision {
	d, ok := beginWorker(s, "worker.model", c)
	if !ok {
		return d
	}
	models := slices.DeleteFunc(slices.Clone(c.Models.Value), func(m Model) bool { return m.ID == "" })
	slices.SortStableFunc(models, func(a, b Model) int { return a.rank() - b.rank() })

	named := d.Effective.State == store.SettingValueSet && d.Effective.Text != providerChoice
	warning, left := "", 0
	rest := func() string {
		if left == 0 {
			return ""
		}
		return fmt.Sprintf(" Models passed over and not named here: %d.", left)
	}
	reject := func(v store.SettingDecisionValue, why string) {
		if len(d.Rejected) == maxRejected || len(v.Text) > maxNameBytes {
			left++
			return
		}
		d.Rejected = append(d.Rejected, store.SettingDecisionRejected{Value: v, Reason: why})
	}
	if named && !slices.ContainsFunc(models, func(m Model) bool { return m.InUse }) {
		reject(d.Effective, "not-offered")
		warning = " The model in use is not one that the provider offers."
	}
	for _, m := range models {
		text := value(m.ID)
		if named && m.InUse {
			text = d.Effective // the setting's own spelling
		}
		why := m.unfit()
		if why == "" && len(text.Text) > maxNameBytes {
			why = "name-too-long"
		}
		if why != "" {
			reject(text, why)
			if named && m.InUse {
				warning = " The model in use " + unfitText[why] + "."
			}
			continue
		}
		reason := "it is strong, the provider lists it"
		if m.Room.usable() {
			reason += ", and its limit has room"
		} else {
			reason += ", and its limit is not known"
		}
		switch {
		case named && m.InUse:
			reason = "the model in use; " + reason
		case m.Default:
			reason = "the provider's default; " + reason
		}
		return propose(d, s, text.Text, text.Text+": "+reason+"."+warning+rest())
	}
	if len(models) == 0 {
		return unknown(d, "The provider lists no models.")
	}
	return unknown(d, "No model that the provider lists is strong and has room."+warning+rest())
}

// rank puts the model in use first and the provider's default second.
func (m Model) rank() int {
	switch {
	case m.InUse:
		return 0
	case m.Default:
		return 1
	}
	return 2
}

var unfitText = map[string]string{
	"weak-model":       "is for advice only",
	"strength-unknown": "has a strength that could not be confirmed",
	"no-room":          "is at its limit",
	"name-too-long":    "has a name that is too long to record",
}

// unfit says why the model is not chosen, or returns "".
func (m Model) unfit() string {
	switch {
	case m.Strength == Weak:
		return "weak-model"
	case m.Strength != Strong:
		return "strength-unknown"
	case m.Room.usable() && !m.Room.Value:
		return "no-room"
	}
	return ""
}

// WorkerEffort chooses the effort of one provider's workers. There is no record
// yet of how well each effort works, so it keeps the one in use when the model
// takes it. Otherwise it leaves the choice to the provider: another effort is
// never put in its place.
func WorkerEffort(s Setting, c Catalog) store.SettingDecision {
	d, ok := beginWorker(s, "worker.effort", c)
	if !ok {
		return d
	}
	effort := d.Effective.Text
	if d.Effective.State != store.SettingValueSet || effort == providerChoice {
		return propose(d, s, providerChoice, "No effort is set, so the provider chooses. There is no record yet that favours another.")
	}
	// Without a model in use, the provider's own default runs.
	i := slices.IndexFunc(c.Models.Value, func(m Model) bool { return m.InUse })
	if i < 0 {
		i = slices.IndexFunc(c.Models.Value, func(m Model) bool { return m.Default })
	}
	if i < 0 {
		return unknown(d, "It is not known which model the provider would use.")
	}
	if c.Models.Value[i].takes(effort) {
		return propose(d, s, effort, "The model takes the effort in use. There is no record yet that favours another.")
	}
	d.Rejected = []store.SettingDecisionRejected{{Value: d.Effective, Reason: "not-offered"}}
	return propose(d, s, providerChoice, "The model does not list the effort in use, so the provider chooses.")
}

// beginWorker reports false when there can be no choice; the record then says why.
func beginWorker(s Setting, rule string, c Catalog) (store.SettingDecision, bool) {
	d := begin(s, rule)
	d.Inputs = []store.SettingDecisionInput{
		input("signed-in", c.SignedIn),
		input("models-listed", Reading[int]{Value: len(c.Models.Value), Known: c.Models.Known,
			Stale: c.Models.Stale, Source: c.Models.Source, At: c.Models.At}),
	}
	switch {
	case !open(&d, s):
	case !c.SignedIn.usable():
		d = unknown(d, "The sign-in of this provider could not be confirmed.")
	case !c.SignedIn.Value:
		d = unknown(d, "This provider is not signed in.")
	case !c.Models.usable():
		d = unknown(d, "The models of this provider are not known.")
	case d.Effective.State != store.SettingValueSet && d.Effective.State != store.SettingValueUnset:
		d = unknown(d, "The value in use could not be read.")
	default:
		return d, true
	}
	return d, false
}
