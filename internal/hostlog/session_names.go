package hostlog

// SessionNames projects the owner's preferences from the conversation index.
// Pin and rename are separate records so concurrent changes from two windows
// preserve one another. Turn identifies the conversation in this index.
type SessionNames map[string]SessionName

type SessionName struct {
	Pinned bool
	Name   Payload
}

const (
	sessionPin   = "conversation.pin"
	sessionUnpin = "conversation.unpin"
	sessionName  = "conversation.name"
)

func PinSession(id string, pinned bool) Entry {
	kind := sessionUnpin
	if pinned {
		kind = sessionPin
	}
	return Entry{Kind: kind, Turn: id}
}

func NameSession(id string, masked Payload) Entry {
	return Entry{Kind: sessionName, Turn: id, Payload: masked}
}

// Apply reads one record in sequence order. Other index records are unrelated.
func (names SessionNames) Apply(r Record) error {
	n := names[r.Turn]
	switch r.Kind {
	case sessionPin, sessionUnpin:
		n.Pinned = r.Kind == sessionPin
	case sessionName:
		n.Name = r.Payload
	default:
		return nil
	}
	names[r.Turn] = n
	return nil
}
