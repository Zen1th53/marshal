package conversation

import "slices"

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
func permitted(p Replay, t Turn) bool {
	second := t.SecondReply
	t.SecondReply = nil
	words := toSaid(t)
	if second != nil {
		words.Reply = inFront(words.Reply, spoken(second.Reply))
	}
	return p.All(t.sources(), words.User, words.Reply) && p.May(t.ID, words.User, words.Reply)
}

func importsFor(p Replay, before []Said) []Said {
	var allowed []Said
	for _, s := range before {
		if p.All(s.Sources, s.User, s.Reply) && p.May(s.Turn, s.User, s.Reply) {
			allowed = append(allowed, s)
		}
	}
	return allowed
}

func historyFor(p Replay, turns []Turn) []Turn {
	var allowed []Turn
	for _, t := range turns {
		if permitted(p, t) {
			t.About = p.Text(t.About)
			t.Before = importsFor(p, t.Before)
			allowed = append(allowed, t)
		}
	}
	return allowed
}

func originFor(p Replay, o *Origin) *Origin {
	if o != nil && p.May("", o.Title, "") {
		return o
	}
	return nil
}

const withheld = "This earlier message could not be shared with the engine, so Marshal did not send it."

func maySend(p Replay, live *running, m Message) bool {
	if !live.queued && len(m.Sources) == 0 {
		return true
	}
	words := toSaid(Turn{Text: m.Text, Files: m.Files})
	if !p.All(m.Sources, words.User, "") {
		return false
	}
	return !live.queued || p.May(live.turn, words.User, "")
}

// ForEngine returns permitted turns for project history, workers and tools.
// Read at dispatch for the recipient. Titles and native sessions have no
// reliable source turn. Open and Conversations remain for the windows.
func (h *Head) ForEngine(conversation, engine string) ([]Said, error) {
	c, err := h.Open(conversation)
	if err != nil {
		return nil, err
	}
	p := h.replay(engine)
	var out []Said
	for _, t := range historyFor(p, c.Turns) {
		if t.State == TurnRunning {
			continue
		}
		words := toSaid(t)
		out = append(out, Said{Sources: t.sources(), Turn: t.ID, User: words.User, Reply: words.Reply})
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
	c, err := h.Open(m.Conversation)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(m.Sources))
	for _, id := range m.Sources {
		seen[id] = true
	}
	m.Sources = slices.Clip(m.Sources)
	for _, t := range slices.Backward(c.Turns) {
		if advice && t.SecondReply != nil && holds(m.Text, t.SecondReply.Reply) {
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
