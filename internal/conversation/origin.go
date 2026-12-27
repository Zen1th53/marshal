package conversation

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/reply"
	"github.com/Zen1th53/marshal/internal/conversation/session"
)

// Which session of an engine a conversation goes on in, and conversations that began
// with the engine itself.

// broughtBackKind and broughtBackKey name the record of BroughtBack.
const broughtBackKind, broughtBackKey = "brought-back", "sessions"

// BroughtBack says that an older copy of the project's records was put in the place of
// what was there. The engines' sessions may know what was said after that copy was made,
// so none from before is opened again: the next message in a conversation opens a new
// one, which is told what the conversation holds. It only saves, so it can also be called
// after Close. The error is a sentence the user can read.
func (h *Head) BroughtBack() error {
	now := time.Now()
	data, err := json.Marshal(now)
	if err != nil || h.needs.Store.Save(Record{Kind: broughtBackKind, Key: broughtBackKey, Time: now, Data: data}) != nil {
		return errors.New("The engines may still know what was said after this copy was made.")
	}
	h.renew()
	return nil
}

// broughtBack is when BroughtBack was called last. When that cannot be read it is now,
// so that no session is opened again.
func (h *Head) broughtBack() time.Time {
	r, found, err := h.needs.Store.Load(broughtBackKind, broughtBackKey)
	var at time.Time
	if err != nil || found && json.Unmarshal(r.Data, &at) != nil {
		return time.Now()
	}
	return at
}

// resume is the engine's session to open again for a message.
func (h *Head) resume(earlier []Turn, origin *Origin, m Message, p Replay) session.Resume {
	var last, first session.Talk
	if n := len(earlier); n > 0 {
		t := earlier[n-1]
		if p.Revision == "" || t.ReplayRevision != p.Revision {
			return session.Resume{}
		}
		last = session.Talk{Engine: t.Engine, Account: t.Account, Session: t.EngineSession, Sent: t.Facts.Sent}
	}
	if origin != nil {
		first = session.Talk{Engine: origin.Engine, Account: origin.Account, Session: origin.Session}
	}
	return session.Which(last, first, m.Engine, m.Account, h.broughtBack())
}

// begins puts the first message of a conversation with an Origin to the engine that
// knows it.
func (m Message) begins() Message {
	if o := m.Origin; o != nil {
		if m.Engine != o.Engine {
			m.Model, m.Effort, m.PermissionMode = "", "", ""
		}
		m.Engine, m.Account = o.Engine, o.Account
	}
	return m
}

func originOf(m Message, earlier []Turn) *Origin {
	if m.Origin == nil && len(earlier) > 0 {
		return earlier[0].Origin
	}
	return m.Origin
}

// answered reports whether the Marshal answered any of the turns to its end.
func answered(turns []Turn) bool {
	for _, t := range turns {
		if t.State == TurnFinished && t.Who != SeatSecond {
			return true
		}
	}
	return false
}

// named is the conversation in a sentence.
func (o *Origin) named() string {
	if o.Title == "" {
		return "the earlier conversation"
	}
	return `"` + o.Title + `"`
}

func (o *Origin) notOpened(engine string) string {
	return engine + " could not open " + o.named() + " again, so your message was not sent. It may not be there any more."
}

func (o *Origin) goesOn(engine string) string {
	return "This goes on from " + o.named() + ", which you had with " + engine + " itself. Only the engine knows what was said there."
}

func (o *Origin) unknown(engine string) string {
	return "The engine does not know what you said with " + engine + " itself before this conversation."
}

// tell puts before what was said in the conversation that something is missing there.
func (o *Origin) tell(engine string, said []reply.Said) []reply.Said {
	missing := "[Before this, the user talked with " + engine + " itself, in " + o.named() + ". What was said there is not known here.]"
	if len(said) == 0 {
		return []reply.Said{{User: missing}}
	}
	said[0].User = missing + "\n" + said[0].User
	return said
}
