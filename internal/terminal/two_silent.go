package terminal

import (
	"slices"
	"strings"
)

// silence is the line that says that one of the two gave no reply. What it says of the
// other one is brought up to date for as long as that one is coming.
type silence struct {
	key   int
	name  string
	other *talk // while the turn lasts
	turn  *turn
	after string // what the other one did, of a turn that is over
}

func (s silence) text() string {
	text := s.name + " fell silent."
	if s.after != "" {
		return text + " " + s.after
	}
	if t := s.turn; t != nil && t.by != nil && !t.unasked && !t.stopped && !t.halted && !s.other.trouble {
		if t.ended {
			return text + " " + t.by.name + " has answered."
		}
		return text + " " + t.by.name + " goes on."
	}
	return text
}

// silenceOf is that line for a turn that is under way.
func (w *window) silenceOf(t *turn) silence {
	if t.by == nil {
		return silence{}
	}
	s := silence{name: t.by.name, other: w.main.beside}
	if t.by.second {
		s.other = w.main
	}
	if s.other != nil {
		s.turn = s.other.turn
	}
	return s
}

func (w *window) tellSilence() {
	for _, s := range w.silent {
		if e := w.main.entry(s.key); e != nil && e.Text != s.text() {
			e.Text = s.text()
			e.Rev++
		}
	}
}

// silenceBefore is that line for a turn that is over. It says that the other one has answered when
// it has. The replies are those of the last turn.
func (w *window) silenceBefore(t *turn, past []Past) silence {
	if t.by == nil {
		return silence{}
	}
	s := silence{name: t.by.name}
	for _, p := range slices.Backward(past) {
		if p.FromUser {
			break
		}
		if p.BySecond != t.by.second && p.Failure == "" && !p.Stopped && !p.CutOff && !p.EndedByMarshal && p.says() {
			s.after = w.headOf(p.By, p.BySecond).name + " has answered."
		}
	}
	return s
}

func (p Past) says() bool {
	return strings.TrimSpace(p.Text) != "" || slices.ContainsFunc(p.Pieces, func(x PastPiece) bool { return strings.TrimSpace(x.Text) != "" })
}
