package marshal

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
)

// scripted says what the script has for each of the two, one line for each message.
type scripted struct {
	*duo
	mu    sync.Mutex
	lines map[string][]string

	before func(engine string, n int) // nil, or called before the words of its n-th message
	heard  map[string][]string
}

// sent is how many messages an engine got, and last the last one of them.
func (s *scripted) sent(engine string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.heard[engine])
}

func (s *scripted) last(engine string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.heard[engine]); n > 0 {
		return s.heard[engine][n-1]
	}
	return ""
}

func (s *scripted) Send(_ context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	engine := s.of(to).order.Engine
	s.mu.Lock()
	say := s.lines[engine][0]
	s.lines[engine] = s.lines[engine][1:]
	if s.heard == nil {
		s.heard = map[string][]string{}
	}
	s.heard[engine] = append(s.heard[engine], m.Text)
	n := len(s.heard[engine])
	s.mu.Unlock()
	if s.before != nil {
		s.before(engine, n)
	}
	out := make(chan engines.Event, 2)
	out <- engines.Event{Kind: engines.KindText, Text: say}
	out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: map[string]string{"codex": "Codex", "claude": "Claude Code"}[engine], TokensIn: 7, TokensOut: 3}}
	close(out)
	return out
}

// A discussion is on the page as the two led it, and so it is after a restart.
func TestADiscussionIsOnThePage(t *testing.T) {
	alone(t)
	s := &scripted{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, lines: map[string][]string{
		"codex":  {"Round the sum once.\n\nVERDICT: GUIDANCE", "PRICES.md says so.\n\nVERDICT: OBJECT", "It still does.\n\nVERDICT: OBJECT"},
		"claude": {"TO THE ADVISER:\nWhy only once?", "TO THE ADVISER:\nThe export needs lines.", "Done."}}}
	folder, state := t.TempDir(), t.TempDir()
	r := beginWith(t, s, folder, state)
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Round every price")
	f = p.until("the question", func(f frame) bool { return f.Decision != nil })
	if len(f.Decision.Choices) != 2 || !strings.Contains(f.raw, "Go the adviser's way") {
		t.Errorf("the choices are %+v", f.Decision.Choices)
	}
	p.decide(f, "Go the adviser's way", "")
	_, turn := p.both("the end", 1)
	lines := func(s shownTurn) string {
		var all []string
		for _, b := range s.Blocks {
			all = append(all, strings.TrimSpace(b.Text))
		}
		return strings.Join(all, "\n")
	}
	check := func(when string, turn shownTurn) {
		t.Helper()
		lead, second := lines(turn), lines(*turn.Second)
		t.Logf("%s\nlead:\n%s\n\nadviser:\n%s", when, lead, second)
		if !strings.HasPrefix(lead, "2 · To the adviser\nWhy only once?\n4 · To the adviser\nThe export needs lines.\n") || !strings.HasSuffix(lead, "· Go the adviser's way\n6 · The lead goes on\nDone.") {
			t.Errorf("%s: the lead", when)
		}
		if second != "1 · Guidance for the lead\nRound the sum once.\n3 · Answer to the lead\nPRICES.md says so.\nThe adviser objects.\n5 · Answer to the lead\nIt still does.\nThe adviser objects." {
			t.Errorf("%s: the adviser", when)
		}
	}
	check("live", turn)
	var known struct{ Conversation struct{ Kept string } }
	_ = json.Unmarshal([]byte(p.last.raw), &known)
	kept := known.Conversation.Kept
	r.close()
	r = beginWith(t, s, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	p.conversation(f, "resume", kept)
	_, turn = p.both("the kept one", 1)
	check("after a restart", turn)
}
