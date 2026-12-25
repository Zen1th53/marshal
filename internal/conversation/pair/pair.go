package pair

import (
	"github.com/Zen1th53/marshal/internal/conversation/pair/quiet"
	"github.com/Zen1th53/marshal/internal/conversation/pair/refused"
	"github.com/Zen1th53/marshal/internal/conversation/pair/told"
)

// Mode is one permission mode as the engine tells it.
type Mode struct{ ID, Name, About string }

// Least chooses the mode for the second; see the node quiet.
func Least(modes []Mode) (id string, ok bool) {
	all := make([]quiet.Mode, len(modes))
	for n, m := range modes {
		all[n] = quiet.Mode(m)
	}
	return quiet.Least(all)
}

// Steps follows which steps were refused; see the node refused.
type Steps struct{ refused.Steps }

// Model is one of the two, by its titles for the screen.
type Model struct{ Engine, Name string }

// Whole is the engine and the model.
func (m Model) Whole() string {
	if m.Name == "" {
		return m.Engine
	}
	return m.Engine + " (" + m.Name + ")"
}

// Short is the engine, and the model only where the other one has the same engine.
func (m Model) Short(other Model) string {
	if m.Engine != "" && m.Engine != other.Engine {
		return m.Engine
	}
	return m.Whole()
}

// Turn is what a model did not hear of one turn. User is empty when it knows the message.
type Turn struct {
	User  string
	Other Model
	Reply string
}

// Missed tells a model what was said without it; see the node told.
func Missed(turns []Turn, toLead bool) string {
	var all []told.Turn
	for _, t := range turns {
		all = append(all, told.Turn{User: t.User, Name: t.Other.Whole(), Reply: t.Reply})
	}
	return told.Missed(all, toLead)
}

// Role is what the second is told first, and Reminder with each later message.
func Role(lead Model) string { return told.Role(lead.Whole()) }

// Reminder goes with each later message to the second, and says who leads now.
func Reminder(lead Model) string { return told.Reminder(lead.Whole()) }

// NotSure is what the user is told before a model of an engine is added as the second, where
// nobody can say whether something keeps the engine from changing files.
func NotSure(engine string) string { return told.NotSure(engine) }

// Loose is why a model of an engine that nothing holds cannot be the second.
func Loose(engine string) string { return told.Loose(engine) }

// Unfit is why a model of an engine cannot be the second.
func Unfit(engine string) string { return told.Unfit(engine) }

// Wrote is why the reply of a second that changed something was ended.
const Wrote = told.Wrote

// Again goes with a message that the second had before Marshal ended by accident.
const Again = told.Again

// InMessage stands in the place of a reply that the message itself holds.
const InMessage = told.InMessage

// ActOn asks the lead to act on a reply of the second.
func ActOn(second Model, reply string) string { return told.ActOn(second.Whole(), reply) }

// Beside marks a reply of the second among what was said earlier.
func Beside(second Model, reply string) string { return told.Beside(second.Whole(), reply) }

// Silent is what the user is told when one of the two gave no whole reply.
func Silent(one Model, why string, other Model) (sentence, button string) {
	return told.Silent(one.Short(other), why, other.Short(one))
}

// Shorten leaves out the middle of a very long text.
func Shorten(text string) string { return told.Shorten(text) }
