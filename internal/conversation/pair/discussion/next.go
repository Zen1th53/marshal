package discussion

import "slices"

// Kind says what is done in one step of a discussion. Way and Order ask the user, and Over ends it.
type Kind string

const (
	Guidance   Kind = "guidance"    // the adviser advises before the lead begins
	Stand      Kind = "stand"       // the lead answers its adviser and does not begin yet
	Work       Kind = "work"        // the lead works, or says what it has against the advice
	Answer     Kind = "answer"      // the adviser answers what the lead said to it
	Way        Kind = "way"         // the user decides whose way it is
	Order      Kind = "order"       // the user decides whether something they ordered is done
	LastWord   Kind = "last-word"   // the lead works, and nothing it says to the adviser counts any more
	Look       Kind = "look"        // the adviser looks at what was done
	Repair     Kind = "repair"      // the lead answers the objection
	Addition   Kind = "addition"    // the lead does what the adviser that agrees still wants
	SecondLook Kind = "second-look" // the adviser looks at the points it raised
	Over       Kind = "over"
)

// Result is what became of a round.
type Result string

const (
	Guided     Result = "guidance-given"
	Nothing    Result = "nothing-to-add"
	Answered   Result = "answered"
	Agreed     Result = "agreed"
	Adds       Result = "adds" // it agrees and wants one small thing more
	Objected   Result = "objected"
	Against    Result = "against"         // it is against what the user ordered, or that was not done
	OnlyChoice Result = "only-the-choice" // it objects to nothing but what the user decided
	Said       Result = "no-verdict"      // it said something without a verdict, which is no agreement
	NotReached Result = "not-reached"
	Stopped    Result = "stopped"

	Asked  Result = "asked"   // the lead said something to its adviser
	WentOn Result = "went-on" // the lead said nothing to it, which is no agreement either
)

// Round is one that is over.
type Round struct {
	Kind   Kind
	Result Result
}

// State is what has happened so far.
type State struct {
	Rounds []Round
	// Done says that the lead did something that can be looked at.
	Done bool
	// Gone says that nothing more goes to the adviser or comes from it in this turn.
	Gone bool
	// Decided says that the user chose whose way it is.
	Decided bool
	// Settled says that the user was asked about their order and has answered. That is another
	// question than whose way it is.
	Settled bool
	// Aside says that the user let go of what they ordered.
	Aside bool
	// Idle says that the lead came to an end and nothing was done: no file changed, and no work
	// was ordered.
	Idle bool
	// Discuss says that the user asked for a discussion: the lead begins only after an answer
	// of its adviser, and not while that one objects.
	Discuss bool
}

// Next is what comes next. A turn that the user stopped, or whose lead failed, is over
// without it. The adviser speaks at most five times and the lead at most four times, or five
// times when the user stands by an order that was left undone.
func Next(s State) Kind {
	if len(s.Rounds) == 0 {
		if s.Gone {
			return Work
		}
		return Guidance
	}
	last := s.Rounds[len(s.Rounds)-1]
	s.Gone = s.Gone || s.fellOut()
	switch last.Kind {
	case Guidance:
		if s.Discuss && !s.Gone {
			return Stand
		}
		return Work
	case Work, Stand:
		if last.Result != Asked || s.Done {
			return s.after()
		}
		if s.Gone { // it has ended without working
			return LastWord
		}
		return Answer
	case Answer:
		switch {
		case s.Gone:
			return LastWord
		case last.Result == Against && !s.Settled: // it is about the user's order, so nobody else decides
			return Order
		case last.Result == Against:
			return LastWord
		case s.count(Answer) < answers && s.Discuss && last.Result == Objected:
			return Stand
		case s.count(Answer) < answers:
			return Work
		case last.Result == Objected && !s.Decided:
			return Way
		}
		return LastWord
	case LastWord:
		return s.after()
	case Order: // the user has decided after the lead had ended
		return LastWord
	case Look:
		switch {
		case s.Gone:
		case (last.Result == Against || s.Idle && !s.Decided) && !s.Settled:
			return Order
		case last.Result == Objected || last.Result == Against && !s.Aside:
			return Repair
		case last.Result == Adds: // nobody looks at that again
			return Addition
		}
	case Repair:
		if !s.Gone {
			return SecondLook
		}
	}
	return Over
}

// Warned reports whether the adviser advised against the order before the work, or the user had
// to stand by it. Then somebody has to look whether it was carried out, also when nothing seems
// to be done.
func (s State) Warned() bool {
	return !s.Aside && (s.Settled || slices.ContainsFunc(s.Rounds, func(r Round) bool { return r.Result == Against }))
}

// Undone reports whether the lead came to an end with nothing done and something speaks for it that
// an order was left out: the lead held back by itself to say something to its adviser, or the two
// spoke and the adviser was against the order or has not taken an objection back. The user has to
// decide then. An unchanged folder alone says nothing, since many a message needs no change. That
// the lead held back in a discussion which the user asked for says nothing either: it was told to.
func (s State) Undone() bool {
	if !s.Idle || s.Settled || s.Decided {
		return false
	}
	spoke, against, open := false, false, false
	for _, r := range s.Rounds {
		if r.Kind == Work && r.Result == Asked {
			return true
		}
		spoke, against = spoke || r.Result == Asked, against || r.Result == Against
		open = r.Result == Objected || open && r.Result != Agreed
	}
	return spoke && (against || open)
}

// Unchanged reports whether the two spoke, and the turn is over with nothing done, without the user
// having let go of what they ordered. It can be an order that both left undone or a message that
// needed no change: nothing that the two said tells which, so it is for the user to see.
func (s State) Unchanged() bool {
	return s.Idle && !s.Aside && slices.ContainsFunc(s.Rounds, func(r Round) bool { return r.Result == Asked })
}

// Refused reports whether the adviser said last that something was not to be done or not done.
func (s State) Refused() bool { return s.Rounds[len(s.Rounds)-1].Result == Against }

// Settle notes what the user decided about their order.
func (s *State) Settle(aside bool) {
	s.Settled, s.Aside = true, aside
	switch last := &s.Rounds[len(s.Rounds)-1]; last.Kind {
	case Work, LastWord, Stand:
		s.Rounds = append(s.Rounds, Round{Kind: Order})
	case Look: // whatever the adviser says of it, the user has seen that it was not done
		last.Result = Against
	}
}

// answers is how often the adviser answers the lead before the work.
const answers = 2

// after is what comes after the work.
func (s State) after() Kind {
	switch {
	case s.Gone:
		return Over
	case s.Undone():
		return Order
	case s.Done:
		return Look
	}
	return Over
}

// fellOut reports whether the adviser was not reached or was stopped in one of its rounds.
func (s State) fellOut() bool {
	for _, r := range s.Rounds {
		if r.Result == NotReached || r.Result == Stopped {
			return true
		}
	}
	return false
}

func (s State) count(kind Kind) int {
	n := 0
	for _, r := range s.Rounds {
		if r.Kind == kind {
			n++
		}
	}
	return n
}
