package pair

import (
	"strconv"
	"strings"
)

// Exchange is one round of the discussion about a message: one of the two models speaks to
// the other, or the lead does what the user asked. Number counts through the turn, over both
// models: 1, 2, 3 …
type Exchange struct {
	Number   int
	Kind     ExchangeKind
	Result   ExchangeResult // empty while it goes on
	CutShort bool           // its time was over, so the words are only a beginning
	Why      string         // a plain sentence: why it was not reached, or its words not passed on
	Refused  bool           // these words go to no other model, so nothing may offer to pass them on
}

// ExchangeKind is what an Exchange is.
type ExchangeKind string

// The kinds. The lead speaks in ToAdviser and Repair, the adviser in the others.
const (
	ExchangeGuidance   ExchangeKind = "guidance"    // before the lead begins
	ExchangeToAdviser  ExchangeKind = "to-adviser"  // the lead works, or says what it has against the advice; the Result tells which
	ExchangeAnswer     ExchangeKind = "answer"      // to the lead
	ExchangeLook       ExchangeKind = "look"        // at the result
	ExchangeRepair     ExchangeKind = "repair"      // or why not
	ExchangeSecondLook ExchangeKind = "second-look" // at the points of the first one
	ExchangeDirect     ExchangeKind = "direct"      // to the user alone; told only where it was Refused
)

// ExchangeResult is how an Exchange ended.
type ExchangeResult string

// The results. Silence is not agreement, so a lead that goes on has only gone on.
const (
	ResultGiven        ExchangeResult = "guidance-given"
	ResultNothingToAdd ExchangeResult = "nothing-to-add"
	ResultAnswered     ExchangeResult = "answered"
	ResultAgreed       ExchangeResult = "agreed"
	ResultObjected     ExchangeResult = "objected"
	ResultNoVerdict    ExchangeResult = "no-verdict"
	ResultNotReached   ExchangeResult = "not-reached"
	ResultStopped      ExchangeResult = "stopped" // also when its time was over
	ResultAsked        ExchangeResult = "asked"
	ResultWentOn       ExchangeResult = "went-on"
)

// Heading is the line over the words of an exchange. The number tells in both columns what
// came first. Before the lead has written that it asks its adviser, it is at work.
func (e Exchange) Heading() string {
	what := map[ExchangeKind]string{
		ExchangeGuidance: "Guidance for the lead", ExchangeToAdviser: "The lead goes on", ExchangeAnswer: "Answer to the lead",
		ExchangeLook: "Look at the result", ExchangeRepair: "Answer to the objection", ExchangeSecondLook: "Second look at the result",
		ExchangeDirect: "Answer to you",
	}[e.Kind]
	switch {
	case e.Result == ResultAsked:
		what = "To the adviser"
	case what == "":
		what = "To the other model"
	}
	if e.Number > 0 {
		return strconv.Itoa(e.Number) + " · " + what
	}
	return what
}

// Outcome is the line below the words of an exchange that has ended; empty when the
// heading, the words and the end of the reply say it all. An opinion must not read like a
// check that was passed, and what nobody said must not read like agreement.
func (e Exchange) Outcome() string {
	switch e.Kind {
	case ExchangeToAdviser:
		return ""
	case ExchangeRepair:
		if e.Result == ResultStopped {
			return "The answer to the objection was not finished."
		}
		return ""
	}
	says := e.outcome()
	if e.Kind == ExchangeDirect {
		says = "" // nobody asked it for a verdict
	}
	if e.CutShort && says == "" {
		says = "Its time was over, so this is only a beginning."
	}
	if e.Why == "" {
		return says
	}
	why := e.Why
	if !strings.ContainsAny(why[len(why)-1:], ".!?") {
		why += "."
	}
	return strings.TrimSpace(why + " " + says)
}

func (e Exchange) outcome() string {
	looks := e.Kind == ExchangeLook || e.Kind == ExchangeSecondLook
	switch e.Result {
	case ResultNothingToAdd:
		return "The adviser has nothing to add."
	case ResultAgreed:
		return "The adviser agrees."
	case ResultObjected:
		if e.Kind == ExchangeSecondLook {
			return "They do not agree."
		}
		return "The adviser objects."
	case ResultNoVerdict:
		return "The adviser did not say whether it agrees."
	case ResultNotReached:
		switch {
		case e.Kind == ExchangeSecondLook:
			return "Nobody looked at this result a second time."
		case looks:
			return "Nobody looked at this result."
		}
		return "The adviser was not reached. The lead goes on without it."
	case ResultStopped:
		if looks {
			return "The look was not finished."
		}
		return "This was not finished."
	}
	return ""
}
