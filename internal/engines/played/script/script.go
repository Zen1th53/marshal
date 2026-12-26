package script

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Script is an engine to play.
type Script struct {
	Speed      time.Duration // the pause after each piece of text
	Starts     time.Duration // how long the engine needs before it says anything
	Changes    time.Duration // how long it needs to change a setting, such as the model
	Remembers  bool          // it goes on with an earlier conversation
	Models     []Model       // the usual one first
	Modes      []Mode        // the usual one first; can be empty
	Context    Room
	Allowances []Allowance

	marks   []mark
	replies []reply
}

// Model is one model. Its levels can be empty.
type Model struct {
	ID, Name, About string
	Levels          []string
	Usual           string
}

// Mode is one permission mode with what it asks about.
type Mode struct {
	ID, Name, About string
	Commands, Rest  bool
	Reads           bool // it writes nothing without a yes
}

// Room is how full the context is. Size 0 is not known.
type Room struct{ Used, Size int64 }

// Allowance is one window of the account.
type Allowance struct {
	Name   string
	Used   float64 // percent
	Window string  // as the protocol writes it, such as PT5H
	Back   time.Duration
}

// mark is a text behind which the user's own words stand.
type mark struct {
	text      string
	paragraph bool
}

type reply struct {
	words  []string // in small letters
	begins string
	always bool
	steps  []Step
}

// Parse reads a script. An error names the line.
func Parse(text string) (*Script, error) {
	top, err := layout(text)
	if err != nil {
		return nil, err
	}
	s := &Script{Speed: 40 * time.Millisecond}
	waiting := 0 // the replies at the end that have no steps yet
	for _, l := range top.below {
		var next reply
		switch l.key {
		case "when":
			for _, word := range parts(l.value, ",") {
				if len(wordsOf(word)) != 1 || wordsOf(word)[0] != strings.ToLower(word) {
					return nil, l.wrong("%q is not one word", word)
				}
				next.words = append(next.words, strings.ToLower(word))
			}
		case "when it begins":
			next.begins = l.value
		case "otherwise":
			next.always = true
		default:
			if len(s.replies) > 0 {
				return nil, l.wrong("%q does not stand between the replies", l.key)
			}
			if len(l.below) > 0 || len(l.text) > 0 {
				return nil, l.wrong("nothing stands below %q", l.key)
			}
			if err := s.about(l); err != nil {
				return nil, err
			}
			continue
		}
		if !next.always && l.value == "" {
			return nil, l.wrong("it does not say when")
		}
		if len(l.text) > 0 {
			return nil, l.wrong("a text stands below a step, such as \"say\"")
		}
		if next.steps, err = steps(l.below); err != nil {
			return nil, err
		}
		s.replies = append(s.replies, next)
		waiting++
		if len(next.steps) > 0 {
			for i := len(s.replies) - waiting; i < len(s.replies); i++ {
				s.replies[i].steps = next.steps
			}
			waiting = 0
		}
	}
	switch {
	case len(s.Models) == 0:
		return nil, errors.New("it names no model")
	case !slices.ContainsFunc(s.replies, func(r reply) bool { return r.always }):
		return nil, errors.New("it has no \"otherwise\"")
	case waiting > 0:
		return nil, errors.New("its last reply has no steps")
	}
	return s, nil
}

// about reads one line of what the engine is.
func (s *Script) about(l *line) (err error) {
	p := append(parts(l.value, "|"), "", "", "", "")
	switch l.key {
	case "speed":
		s.Speed, err = span(l, l.value)
	case "starts in":
		s.Starts, err = span(l, l.value)
	case "changes in":
		s.Changes, err = span(l, l.value)
	case "remembers":
		if s.Remembers = true; l.value != "" {
			return l.wrong("nothing stands behind \"remembers\"")
		}
	case "model":
		m := Model{ID: p[0], Name: p[1], About: p[2]}
		if m.ID == "" || m.Name == "" || slices.ContainsFunc(s.Models, func(other Model) bool { return other.ID == m.ID }) {
			return l.wrong("a model has an ID of its own and a name")
		}
		marked := false
		for _, level := range parts(p[3], ",") {
			name, usual := strings.CutSuffix(level, "*")
			if name == "" || slices.Contains(m.Levels, name) || usual && marked {
				return l.wrong("each effort needs a distinct name and only one can be the usual effort")
			}
			marked = marked || usual
			if m.Levels = append(m.Levels, name); usual || m.Usual == "" {
				m.Usual = name
			}
		}
		s.Models = append(s.Models, m)
	case "mode":
		m := Mode{ID: p[0], Name: p[1], About: p[2]}
		if m.ID == "" || m.Name == "" || slices.ContainsFunc(s.Modes, func(other Mode) bool { return other.ID == m.ID }) {
			return l.wrong("a mode has an ID of its own and a name")
		}
		switch p[3] {
		case "asks for everything":
			m.Commands, m.Rest = true, true
		case "asks for commands":
			m.Commands = true
		case "asks nothing":
		case "only reads":
			m.Commands, m.Rest, m.Reads = true, true, true
		default:
			return l.wrong("a mode ends in \"asks for everything\", \"asks for commands\", \"asks nothing\" or \"only reads\"")
		}
		s.Modes = append(s.Modes, m)
	case "context":
		s.Context, err = room(l)
	case "allowance":
		a := Allowance{Name: p[0]}
		var bad error
		if a.Used, bad = strconv.ParseFloat(strings.TrimSuffix(p[1], "%"), 64); bad != nil || !(a.Used >= 0 && a.Used <= 100) {
			return l.wrong("an allowance is \"name | 42%% | 5h | 2h10m\"")
		}
		if a.Window, bad = window(p[2]); bad != nil {
			return l.wrong("the length of a window is such as 5h or 7d")
		}
		a.Back, err = span(l, p[3])
		s.Allowances = append(s.Allowances, a)
	case "message from", "paragraph from":
		if l.value == "" {
			return l.wrong("the text is missing")
		}
		s.marks = append(s.marks, mark{l.value, l.key == "paragraph from"})
	default:
		return l.wrong("%q is not known here", l.key)
	}
	return err
}

// Reply is the reply to a message: what the user said in it, and the steps.
func (s *Script) Reply(message string) (said string, all []Step) {
	message = strings.TrimSpace(message)
	said = message
	for _, m := range s.marks {
		if at := strings.LastIndex(message, m.text); at >= 0 {
			said = strings.TrimSpace(message[at+len(m.text):])
			if m.paragraph {
				said, _, _ = strings.Cut(said, "\n\n")
			}
			break
		}
	}
	words := wordsOf(said)
	for _, r := range s.replies {
		if r.always || r.begins != "" && strings.HasPrefix(message, r.begins) ||
			slices.ContainsFunc(r.words, func(w string) bool { return slices.Contains(words, w) }) {
			return said, r.steps
		}
	}
	return said, nil
}

func wordsOf(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// parts are the pieces of a value, without the spaces around them.
func parts(value, between string) (all []string) {
	if value == "" {
		return nil
	}
	for _, part := range strings.Split(value, between) {
		all = append(all, strings.TrimSpace(part))
	}
	return all
}

func span(l *line, text string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(text, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 && n < 1000 {
			return time.Duration(n) * 24 * time.Hour, nil
		}
	}
	d, err := time.ParseDuration(text)
	if err != nil || d < 0 {
		return 0, l.wrong("%q is not a time such as 500ms, 2s or 5h", text)
	}
	return d, nil
}

func window(text string) (string, error) {
	for unit, form := range map[string][2]string{"h": {"PT", "H"}, "d": {"P", "D"}} {
		if number, ok := strings.CutSuffix(text, unit); ok {
			n, err := strconv.Atoi(number)
			if err == nil && n > 0 {
				return form[0] + number + form[1], nil
			}
		}
	}
	return "", errors.New("no window")
}

func room(l *line) (r Room, err error) {
	used, size, _ := strings.Cut(l.value, " of ")
	var bad [2]error
	r.Used, bad[0] = strconv.ParseInt(strings.TrimSpace(used), 10, 64)
	r.Size, bad[1] = strconv.ParseInt(strings.TrimSpace(size), 10, 64)
	if bad != [2]error{} || r.Used < 0 || r.Size <= 0 {
		return Room{}, l.wrong("the context is such as \"48000 of 200000\"")
	}
	return r, nil
}
