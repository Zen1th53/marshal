package console

import (
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

type threadSection uint8

const (
	bodyRow threadSection = iota
	footerRow
	afterRow
	adviceRow
	mergeRow
)

// Find works on logical rows, before wrapping or clipping. The source byte
// survives a width change. Skip clocks, chrome and disclosed output.
func (l ThreadLayout) Find(query string) []ThreadScroll {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	var hits []ThreadScroll
	check := func(key ThreadScroll, text string) {
		text = threadClean(text)
		folded := strings.ToLower(text)
		i := strings.Index(folded, query)
		if i < 0 {
			return
		}
		if key.section == mergeRow {
			hits = append(hits, key)
			return
		}
		if key.outcome {
			i = 0
		} else if i > 0 {
			// Case conversion may change the byte width of a rune.
			count := utf8.RuneCountInString(folded[:i])
			for pos := range text {
				if count == 0 {
					i = pos
					break
				}
				count--
			}
		}
		key.offset = i
		hits = append(hits, key)
	}
	for _, t := range l.turns {
		check(ThreadScroll{turn: t.ID}, t.Prompt)
		for _, b := range t.Blocks {
			k := ThreadScroll{turn: t.ID, block: b.ID}
			switch b.Kind {
			case chattransport.EventText:
				check(k, b.Text)
			case vm.BlockNote:
				check(k, noteText(b))
			case chattransport.EventToolUse, vm.BlockToolGroup:
				if strings.Contains(strings.ToLower(toolSummary(b)+" "+b.Detail), query) {
					hits = append(hits, k)
				}
			}
		}
		if t.Cut != "" {
			check(ThreadScroll{turn: t.ID, outcome: true}, t.Cut+" "+t.CutAdvice())
		}
		for i, line := range l.view.Merges[t.ID] {
			check(ThreadScroll{turn: t.ID, outcome: true, section: mergeRow, offset: i}, line)
		}
		if t.After != "" {
			check(ThreadScroll{turn: t.ID, outcome: true, section: afterRow}, t.After)
		}
	}
	return hits
}

func (l ThreadLayout) current(s ThreadScroll) int {
	if s.turn == "" {
		return len(l.turns) - 1
	}
	for i, t := range l.turns {
		if t.ID == s.turn {
			return i
		}
	}
	return 0
}

// Prompt moves between owner messages. From the tail, back first reveals
// the most recent prompt, even if its reply fills many screens.
func (l ThreadLayout) Prompt(s ThreadScroll, delta int) ThreadScroll {
	if len(l.turns) == 0 {
		return s
	}
	i, step := l.current(s), -1
	if delta > 0 {
		step = 1
	}
	if delta > 0 || s.turn != "" && s.block == 0 && !s.outcome && s.offset <= 0 {
		i += delta
	}
	for i >= 0 && i < len(l.turns) && l.turns[i].FromMarshal {
		i += step
	}
	if i >= len(l.turns) {
		return ThreadScroll{}
	}
	return ThreadScroll{turn: l.turns[max(i, 0)].ID}
}

func (l ThreadLayout) Reply(s ThreadScroll) string {
	if len(l.turns) == 0 {
		return ""
	}
	var parts []string
	for _, b := range l.turns[l.current(s)].Blocks {
		if b.Kind == chattransport.EventText {
			parts = append(parts, b.Text)
		}
	}
	return threadClean(strings.Join(parts, "\n\n"))
}

// Tool returns the selected call, or moves through calls in journal order.
func (l ThreadLayout) Tool(s ThreadScroll, delta int) (ThreadScroll, vm.ThreadBlock) {
	var keys []ThreadScroll
	var calls []vm.ThreadBlock
	at := -1
	for _, t := range l.turns {
		for _, b := range t.Blocks {
			if b.Kind != chattransport.EventToolUse && b.Kind != vm.BlockToolGroup {
				continue
			}
			if t.ID == s.turn && b.ID == s.block {
				at = len(keys)
			}
			keys = append(keys, ThreadScroll{turn: t.ID, block: b.ID})
			calls = append(calls, b)
		}
	}
	if len(keys) == 0 {
		return s, vm.ThreadBlock{}
	}
	if at < 0 {
		at = len(keys) - 1
		for i, k := range keys {
			if k.turn == s.turn {
				at = i
				break
			}
		}
	} else {
		at = (at + delta + len(keys)) % len(keys)
	}
	return keys[at], calls[at]
}
