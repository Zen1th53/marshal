package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The mouse in an own conversation: one click answers a card, and one click on
// the model, the level or the mode in the first line opens a list where the next
// click chooses. Every frame says anew what is where.

type handAction string

const (
	handAllow  handAction = "allow"
	handRefuse handAction = "refuse"
	handOption handAction = "option" // of a question; its number is n
	handSend   handAction = "send"   // the marked answers
	handList   handAction = "list"   // opens the list of the choice what
	handChoice handAction = "choice" // sets what to id
	handOutput handAction = "output" // shows more or less of what the call id printed
	handGoOn   handAction = "go on"  // with the earlier conversation id
	handWord   handAction = "word"   // of the last line; it sends key
)

// handSpot is a place of the drawn frame: a row and the columns from from up to
// to, all counted from 0. to is 0 for the whole row.
type handSpot struct {
	row, from, to int
	action        handAction
	n             int
	what          string
	id            control.Ref
	key           KeyEvent
}

// handWords are the words of the last line that name a key, and that key.
var handWords = []struct {
	text string
	key  KeyEvent
}{
	{"/ commands", KeyEvent{Type: KeyRune, Rune: '/'}},
	{"@ files", KeyEvent{Type: KeyRune, Rune: '@'}},
	{"F11 Marshal", KeyEvent{Type: KeyF11}},
	{"Ctrl+Y copy", KeyEvent{Type: KeyCtrlY}},
	{"Esc stops the answer", KeyEvent{Type: KeyEsc}},
}

// wordKey is the key named by the word of the last line that was clicked.
func (s *handSession) wordKey(event KeyEvent) (KeyEvent, bool) {
	if event.Type != KeyMouse || event.MouseButton != 0 || event.MouseRelease {
		return KeyEvent{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.spots {
		if p.action == handWord && p.row == event.MouseRow-1 && event.MouseColumn-1 >= p.from && event.MouseColumn-1 < p.to {
			key := p.key
			key.At = event.At
			return key, true
		}
	}
	return KeyEvent{}, false
}

// handPick is the open list of the models, levels or modes; what is empty
// without one.
type handPick struct {
	what string
	at   control.Ref // the row the arrows are on
}

// handSetting is one choice of the conversation as the owner calls it.
type handSetting struct {
	command, what string
	choices       control.Choices
	op            func(control.Ref) control.SessionOperation
}

func handSettings(facts *control.SessionFacts) []handSetting {
	if facts == nil {
		facts = &control.SessionFacts{}
	}
	return []handSetting{
		{"model", "model", facts.Model, func(r control.Ref) control.SessionOperation { return control.ChooseModel{Model: r} }},
		{"effort", "thinking level", facts.Level, func(r control.Ref) control.SessionOperation { return control.ChooseLevel{Level: r} }},
		{"mode", "mode", facts.Mode, func(r control.Ref) control.SessionOperation { return control.ChooseMode{Mode: r} }},
	}
}

func (s *handSession) settingLocked(what string) (handSetting, bool) {
	for _, c := range handSettings(s.facts) {
		if c.what == what {
			return c, true
		}
	}
	return handSetting{}, false
}

// click carries out a press of the left button on the drawn frame. False means
// that nothing is there.
func (s *handSession) click(event KeyEvent) bool {
	if event.Type != KeyMouse || event.MouseButton != 0 || event.MouseRelease {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	row, col := event.MouseRow-1, event.MouseColumn-1
	at := slices.IndexFunc(s.spots, func(p handSpot) bool {
		return p.row == row && (p.to == 0 || col >= p.from && col < p.to)
	})
	if at < 0 {
		open := s.pick.what != ""
		s.pick = handPick{}
		return open
	}
	switch spot := s.spots[at]; spot.action {
	case handList:
		if s.pick.what == spot.what {
			s.pick = handPick{}
		} else {
			s.listLocked(spot.what)
		}
	case handChoice:
		s.chooseLocked(spot.what, spot.id)
	case handOutput:
		s.clickOutputLocked(string(spot.id))
	case handGoOn:
		s.goOnLocked(spot.id)
	default:
		s.clickCardLocked(event, spot)
	}
	return true
}

// clickCardLocked answers the drawn card. A text in the message box stays there.
func (s *handSession) clickCardLocked(event KeyEvent, spot handSpot) {
	when := event.At
	if when.IsZero() {
		when = time.Now()
	}
	if s.drawn == (handCard{}) || s.drawn != s.cardNowLocked() || when.Sub(s.drawnAt) < handCardSettles {
		return
	}
	if s.drawn.lost != "" {
		if spot.action == handAgain || spot.action == handLeave {
			s.settleLostLocked(spot.action == handAgain)
		}
		return
	}
	switch question := s.questionLocked(); {
	case question == nil && (spot.action == handAllow || spot.action == handRefuse):
		s.decideLocked(spot.action == handAllow)
	case question != nil && spot.action == handOption:
		s.optionLocked(question, spot.n)
	case question != nil && spot.action == handSend && len(s.picked) > 0:
		s.answerLocked(s.picked)
	}
}

// listLocked opens the list of a choice, or says why there is none.
func (s *handSession) listLocked(what string) {
	c, ok := s.settingLocked(what)
	if !ok {
		return
	}
	if len(c.choices.Options) == 0 {
		s.noteLocked(chat.Note, handChoices(s.name, c.command, c.what, c.choices))
		return
	}
	s.pick = handPick{what: what, at: c.choices.Current}
}

func (s *handSession) chooseLocked(what string, id control.Ref) {
	s.pick = handPick{}
	if c, ok := s.settingLocked(what); ok && id != "" && id != c.choices.Current {
		s.choose(context.Background(), c.op(id), c.what, string(id))
	}
}

// pickKeyLocked takes the keys of the open list. Any other key closes it and goes
// where it always goes.
func (s *handSession) pickKeyLocked(event KeyEvent) bool {
	c, ok := s.settingLocked(s.pick.what)
	if !ok || len(s.asks) > 0 {
		s.pick = handPick{}
		return false
	}
	step := 0
	switch {
	case event.Type == KeyUp, event.Type == KeyMouse && event.MouseButton == 64:
		step = -1
	case event.Type == KeyDown, event.Type == KeyMouse && event.MouseButton == 65:
		step = 1
	case event.Type == KeyMouse:
		return false
	case event.Type == KeyEsc:
		s.pick = handPick{}
		return true
	case event.Type == KeyEnter:
		s.chooseLocked(s.pick.what, s.pick.at)
		return true
	default:
		s.pick = handPick{}
		return false
	}
	options := c.choices.Options
	at := slices.IndexFunc(options, func(o control.Choice) bool { return o.ID == s.pick.at })
	if at < 0 && step < 0 {
		at = len(options)
	}
	for at += step; at >= 0 && at < len(options); at += step {
		if options[at].Forbidden == "" {
			s.pick.at = options[at].ID
			break
		}
	}
	return true
}

// pickLinesLocked draws the open list in at most room rows. Its spots count from
// its own first row.
func (s *handSession) pickLinesLocked(cols, room int, st chat.Style, shown func(string) string) ([]string, []handSpot) {
	c, ok := s.settingLocked(s.pick.what)
	options := c.choices.Options
	if !ok || cols < 20 || room < 2 || len(options) == 0 {
		return nil, nil
	}
	sep, mark := " · ", "› "
	if !st.Unicode {
		sep, mark = " - ", "> "
	}
	title := "Click the " + c.what + " to use" + sep + "arrows and Enter work too" + sep + "Esc closes"
	show := min(len(options), composerShown, room-1)
	at := slices.IndexFunc(options, func(o control.Choice) bool { return o.ID == s.pick.at })
	if show < len(options) {
		title += sep + fmt.Sprintf("%d of %d", max(at, 0)+1, len(options))
	}
	line := func(tone func(string) string, text string) string {
		return tone(" " + Truncate(shown(text), cols-1))
	}
	out, spots := []string{line(st.Accent, title)}, []handSpot(nil)
	first := min(max(0, at-show/2), len(options)-show)
	for _, o := range options[first : first+show] {
		text, tone := "  ", st.Dim
		if o.ID == s.pick.at {
			text, tone = mark, st.Accent
		}
		if o.ID == c.choices.Current {
			text += "* "
		} else {
			text += "  "
		}
		text += string(o.ID)
		if o.Name != "" && o.Name != string(o.ID) {
			text += "  " + o.Name
		}
		if o.Forbidden != "" {
			text += "  (" + o.Forbidden + ")"
		} else {
			spots = append(spots, handSpot{row: len(out), action: handChoice, what: c.what, id: o.ID})
		}
		out = append(out, line(tone, text))
	}
	return out, spots
}

// headerSpotsLocked finds the choices in the drawn first line. They are named at
// its end, see choicesLocked, and a narrow window cuts the last ones off.
func (s *handSession) headerSpotsLocked(row int, line string) []handSpot {
	var named []handSetting
	for _, c := range handSettings(s.facts) {
		if c.choices.Current != "" {
			named = append(named, c)
		}
	}
	line = StripANSI(line)
	for ; len(named) > 0; named = named[:len(named)-1] {
		var words []string
		for _, c := range named {
			words = append(words, string(c.choices.Current))
		}
		at := strings.LastIndex(line, strings.Join(words, ", "))
		if at < 0 {
			continue
		}
		var spots []handSpot
		for i, c := range named {
			from := VisibleLen(line[:at])
			spots = append(spots, handSpot{row: row, from: from, to: from + VisibleLen(words[i]), action: handList, what: c.what})
			at += len(words[i]) + len(", ")
		}
		return spots
	}
	return nil
}

// wordSpot is where word stands in a drawn line.
func wordSpot(row int, line, word string, action handAction) []handSpot {
	line = StripANSI(line)
	at := strings.Index(line, word)
	if at < 0 {
		return nil
	}
	from := VisibleLen(line[:at])
	return []handSpot{{row: row, from: from, to: from + VisibleLen(word), action: action}}
}

// decideLocked allows or refuses the request of the card.
func (s *handSession) decideLocked(allow bool) {
	card := s.asks[0]
	s.asks = s.asks[1:]
	s.firstAskLocked()
	s.do(control.AnswerPermission{ID: card.ID, Allow: allow && !card.NeedsAnswers}, nil)
}

// optionLocked answers with one option of the question, or marks it when the
// question takes several.
func (s *handSession) optionLocked(question *control.PermissionQuestion, n int) {
	if n < 0 || n >= len(question.Options) {
		return
	}
	label := string(question.Options[n].Label)
	if !question.Multiple {
		s.answerLocked([]string{label})
		return
	}
	if at := slices.Index(s.picked, label); at >= 0 {
		s.picked = slices.Delete(s.picked, at, at+1)
	} else {
		s.picked = append(s.picked, label)
	}
}

// answerLocked answers the question of the card. The answers go to the provider
// with the last one.
func (s *handSession) answerLocked(values []string) {
	card, question := s.asks[0], s.questionLocked()
	s.answers = append(s.answers, chattransport.Answer{Question: string(question.ID), Values: values})
	s.picked = nil
	if len(s.answers) < len(card.Questions) {
		return
	}
	s.sendAnswersLocked(card)
}
