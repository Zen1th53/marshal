package pair

import (
	"github.com/Zen1th53/marshal/internal/conversation/pair/discussion"
	"github.com/Zen1th53/marshal/internal/conversation/pair/told"
)

// The discussion of the two; see the node discussion.
type (
	Kind   = discussion.Kind
	Result = discussion.Result
	Round  = discussion.Round
	State  = discussion.State
	Hold   = discussion.Hold
)

const (
	Guidance   = discussion.Guidance
	Stand      = discussion.Stand
	Work       = discussion.Work
	Answer     = discussion.Answer
	Way        = discussion.Way
	Order      = discussion.Order
	LastWord   = discussion.LastWord
	Look       = discussion.Look
	Repair     = discussion.Repair
	Addition   = discussion.Addition
	SecondLook = discussion.SecondLook
	Over       = discussion.Over

	Guided     = discussion.Guided
	Nothing    = discussion.Nothing
	Answered   = discussion.Answered
	Agreed     = discussion.Agreed
	Adds       = discussion.Adds
	Objected   = discussion.Objected
	Against    = discussion.Against
	OnlyChoice = discussion.OnlyChoice
	Said       = discussion.Said
	NotReached = discussion.NotReached
	Stopped    = discussion.Stopped
	Asked      = discussion.Asked
	WentOn     = discussion.WentOn
)

// Next is what comes next.
func Next(s State) Kind { return discussion.Next(s) }

// NewHold takes the marker lines out of what the lead or the adviser writes.
func NewHold(lead bool) *Hold { return discussion.NewHold(lead) }

// Whole leaves out a sentence at the end that was cut off.
func Whole(text string) string { return discussion.Whole(text) }

// Words are what a message of the discussion is made of; see the node told.
type Words = told.Words

// Choice is one click of the user between the two; see the node told.
type Choice = told.Choice

// Whose way the user chose, and what they said about their order.
const (
	LeadsWay    = told.Leads
	AdvisersWay = told.Advisers
	AsOrdered   = told.Ordered
	LeftAside   = told.Aside
)

// WorkOn is the work after an answer of the adviser: the engine has the user's message already.
const WorkOn Kind = "work-on"

// StandAgain is a further answer of the lead to its adviser: the engine has the user's message
// already.
const StandAgain Kind = "stand-again"

// Gist is the beginning of what one of the two said, short enough for a question to the user.
func Gist(text string) string { return told.Gist(text, told.Short) }

// OwnWay is the way that one of the two named in what it said, or "".
func OwnWay(text string) string { return told.OwnWay(text) }

// LookGist is Gist of what the adviser said at a look.
func LookGist(text string) string { return told.Gist(text, told.Long) }

// Tell is what one of the two is told in a round.
func Tell(kind Kind, w Words) string { return told.Round(string(kind), w) }
