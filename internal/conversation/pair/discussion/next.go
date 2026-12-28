package discussion

// Kind says what is done in one step of a discussion. Way asks the user, and Over ends it.
type Kind string

const (
	Guidance   Kind = "guidance"    // the adviser advises before the lead begins
	Stand      Kind = "stand"       // the lead answers its adviser and does not begin yet
	Work       Kind = "work"        // the lead works, or says what it has against the advice
	Answer     Kind = "answer"      // the adviser answers what the lead said to it
	Way        Kind = "way"         // the user decides whose way it is
	LastWord   Kind = "last-word"   // the lead works, and nothing it says to the adviser counts any more
	Look       Kind = "look"        // the adviser looks at what was done
	Repair     Kind = "repair"      // the lead answers the objection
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
	Objected   Result = "objected"
	Said       Result = "no-verdict" // it said something without a verdict, which is no agreement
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
	// Discuss says that the user asked for a discussion: the lead begins only after an answer
	// of its adviser, and not while that one objects.
	Discuss bool
}

// Next is what comes next. A turn that the user stopped, or whose lead failed, is over
// without it. The adviser speaks at most five times and the lead at most four times.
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
	case Look:
		if last.Result == Objected && !s.Gone {
			return Repair
		}
	case Repair:
		if !s.Gone {
			return SecondLook
		}
	}
	return Over
}

// answers is how often the adviser answers the lead before the work.
const answers = 2

// after is what comes after the work.
func (s State) after() Kind {
	if s.Done && !s.Gone {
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
