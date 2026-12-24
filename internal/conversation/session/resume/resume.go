package resume

import "time"

// Talk is a session of an engine in which something was said. It belongs to one account.
type Talk struct {
	Engine  string
	Account string
	Session string    // the engine's own name of it, or empty
	Sent    time.Time // when the last message in it was sent
}

// Order is the session to open again, or empty for a new one. Copy leaves that one as
// it is and goes on with a copy of it.
type Order struct {
	Session string
	Copy    bool
}

// Which chooses for an engine and its account. last is the session of the
// conversation's last turn, and knows all that was said. It does not count when it was
// used before since: then the conversation was put back to an earlier state, and the
// session may know more. origin is the one that the user had with the engine before the
// conversation; it knows nothing of the conversation itself.
func Which(last, origin Talk, engine, account string, since time.Time) Order {
	fits := func(t Talk) bool { return t.Session != "" && t.Engine == engine && t.Account == account }
	switch {
	case fits(last) && !last.Sent.Before(since):
		return Order{Session: last.Session}
	case fits(origin):
		return Order{Session: origin.Session, Copy: true}
	}
	return Order{}
}
