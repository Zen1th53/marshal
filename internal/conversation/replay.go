package conversation

import (
	"errors"
	"slices"
	"time"
)

// sources includes messages added while a reply was streaming.
func (t Turn) sources() []string {
	ids := slices.Clip(t.Sources)
	for _, part := range t.Reply {
		if part.Added != nil {
			ids = append(ids, part.Added.ID)
		}
	}
	return ids
}

// permitted checks both voices together before either reply is shortened.
func permitted(p Replay, t Turn, oldest time.Time) bool {
	words := toSaid(Turn{Text: t.Text, About: t.About, Files: t.Files})
	words.Reply = spokenWithPlans(t.Reply, false)
	if second := t.SecondReply; second != nil {
		words.Reply = inFront(words.Reply, spokenWithPlans(second.Reply, false))
	}
	return p.Check(append([]string{t.ID}, t.sources()...), oldest, words.User, words.Reply)
}

func permittedImport(p Replay, s Said) bool {
	return p.Check(append([]string{s.Turn}, s.Sources...), s.Oldest, s.User, s.Reply)
}

func importsFor(p Replay, before []Said) []Said {
	var allowed []Said
	for _, s := range before {
		if permittedImport(p, s) {
			allowed = append(allowed, s)
		}
	}
	return allowed
}

// Dates are taken from the original stored turns, never from a copy's
// creation date. Missing or pruned sources leave the age unknown.
func sourceDates(turns []Turn) map[string]time.Time {
	dates := make(map[string]time.Time, len(turns))
	for _, t := range turns {
		// A waiting message enters the conversation when its turn starts.
		oldest := oldestSource(dates, t.Sources, t.Facts.Sent)
		dates[t.ID] = oldest
		// Additions are stored inside this turn, not as earlier turns.
		for _, part := range t.Reply {
			if part.Added != nil {
				dates[part.Added.ID] = oldest
			}
		}
	}
	return dates
}

func oldestSource(dates map[string]time.Time, ids []string, oldest time.Time) time.Time {
	for _, id := range ids {
		if at := dates[id]; at.Before(oldest) {
			oldest = at
		}
	}
	return oldest
}

func historyFor(p Replay, turns []Turn) []Turn {
	dates := sourceDates(turns)
	var allowed []Turn
	for _, t := range turns {
		if permitted(p, t, dates[t.ID]) {
			t.About = p.Text(t.About)
			t.Before = importsFor(p, t.Before)
			allowed = append(allowed, t)
		}
	}
	return allowed
}

// markWithheld marks what historyFor and importsFor leave out.
func markWithheld(p Replay, c *Conversation) {
	mark := func(before []Said) {
		for i := range before {
			before[i].Withheld = !permittedImport(p, before[i])
		}
	}
	mark(c.Before)
	dates := sourceDates(c.Turns)
	for i := range c.Turns {
		t := &c.Turns[i]
		mark(t.Before)
		t.Withheld = t.State != TurnRunning && !permitted(p, *t, dates[t.ID])
	}
}

func originFor(p Replay, o *Origin) *Origin {
	if o == nil || p.May("", o.Title, "") {
		return o
	}
	// A safe title does not make the native session safe to reopen.
	if title := p.Text(o.Title); title != "" {
		copy := *o
		copy.Session = ""
		return &copy
	}
	return nil
}

// Memory supplies its own filtered introduction. Older policies without
// a separate wording check still require permission for unsourced text.
func introduction(p Replay, known string) string {
	if p.AllowText == nil {
		return p.Text(known)
	}
	return known
}

const withheld = "Marshal could not reuse this message, possibly because you forgot a memory — you can send your request as a new message."

var errHeld = errors.New(withheld)

func maySend(p Replay, live *running, m Message, earlier []Turn, continuing bool) bool {
	if !continuing && len(m.Sources) == 0 {
		return true
	}
	words := toSaid(Turn{Text: m.Text, Files: m.Files})
	ids := slices.Clone(m.Sources)
	if live.queued || continuing {
		ids = append(ids, live.turn)
	}
	oldest := live.sent
	if len(m.Sources) > 0 {
		oldest = oldestSource(sourceDates(earlier), m.Sources, oldest)
	}
	return p.Check(ids, oldest, words.User, "")
}

// ForEngine returns permitted turns for project history, workers and tools.
// Read at dispatch for the recipient. Titles and native sessions have no
// reliable source turn. Open and Conversations remain for the windows.
func (h *Head) ForEngine(conversation, engine string) ([]Said, error) {
	c, err := h.open(conversation)
	if err != nil {
		return nil, err
	}
	p := h.replay(engine)
	var out []Said
	dates := sourceDates(c.Turns)
	for _, t := range c.Turns {
		if t.State == TurnRunning || !permitted(p, t, dates[t.ID]) {
			continue
		}
		t.About = p.Text(t.About)
		words := toSaid(t)
		out = append(out, Said{Oldest: dates[t.ID], Sources: t.sources(), Turn: t.ID, User: words.User, Reply: words.Reply})
	}
	return out, nil
}

func (h *Head) previous(p Replay, conversation, engine string) string {
	if h.needs.Previous == nil || p.Allow == nil {
		return ""
	}
	var text string
	for _, s := range importsFor(p, h.needs.Previous(conversation, engine)) {
		if text == "" {
			text = "Earlier conversations in this project:"
		}
		text += "\nThe user said: " + s.User + "\nThe answer was: " + s.Reply
		if runes := []rune(text); len(runes) > 4000 {
			return string(runes[:4000])
		}
	}
	return text
}

// linkSources follows explicit links and recognizes the window's action to
// forward advice. Save the ancestry with the message so it survives pruning.
func (h *Head) linkSources(m *Message) error {
	advice := m.Who == SeatLead && len(m.Sources) == 0
	if !advice && len(m.Sources) == 0 {
		return nil
	}
	c, err := h.open(m.Conversation)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(m.Sources))
	for _, id := range m.Sources {
		seen[id] = true
	}
	m.Sources = slices.Clip(m.Sources)
	for _, t := range slices.Backward(c.Turns) {
		if advice && t.SecondReply != nil {
			if err := t.SecondReply.refuses(m.Text); err != nil {
				return err
			}
		}
		if advice && t.SecondReply != nil && holds(m.Text, t.SecondReply.toActOn()) {
			m.Sources = []string{t.ID}
			seen[t.ID] = true
			advice = false
		}
		if seen[t.ID] {
			for _, id := range t.sources() {
				if !seen[id] {
					seen[id] = true
					m.Sources = append(m.Sources, id)
				}
			}
		}
	}
	return nil
}

// A named selection belongs to the user's current message. Unnamed
// context can include an earlier question, and retries reuse stored text.
func (m Message) aboutFor(p Replay) string {
	if len(m.Sources) == 0 && m.AboutName != "" {
		return m.About
	}
	return p.Text(m.About)
}
