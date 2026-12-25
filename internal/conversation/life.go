package conversation

// What the user is told from the moment of sending until the engine says something: only
// what Marshal does then, and never that the engine thinks before the engine says so.

const (
	sendingLine = "Sending your message…"
	waitingLine = "Waiting for the first word…"
)

// startingLine is told while an engine is opened, which can take seconds.
func (h *Head) startingLine(engine string) string {
	title, _ := h.titles(engine, "", "")
	if title == "" {
		title = "the engine"
	}
	return "Starting " + title + "…"
}

// firstWord passes on what comes of one reply, and says that the engine is silent until its
// first word, thought or step has come.
type firstWord struct {
	tell func(Event)
	came bool
}

// sent says that the engine has the message.
func (w *firstWord) sent() { w.tell(Event{Kind: Progress, Text: waitingLine}) }

func (w *firstWord) pass(ev Event) {
	w.tell(ev)
	switch ev.Kind {
	case Progress, TriesAgain, ContextFilled, ModeChanged:
	case Note, AddedToTurn: // it takes the line away, and the engine is still silent
		if !w.came {
			w.sent()
		}
	default:
		w.came = true
	}
}
