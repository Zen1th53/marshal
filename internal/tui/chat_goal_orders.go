package tui

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// "Save the goal: …" can carry orders for the Marshal behind the goal: "Save
// the goal: a tide command. Make one task for it and build it." The goal and
// the orders are told apart only when every sentence from the first order on
// is nothing but orders in a closed form. Anything less certain is left whole
// for the Marshal, and a goal that holds no order is saved as it was written.

const goalOrderProviders = `codex|claude|antigravity|agy|opencode`

var (
	goalSentenceBreak  = regexp.MustCompile(`[;\r\n]+|[.!?]["'”’»)]*\s+`)
	goalClauseBreak    = regexp.MustCompile(`(?i)\s*,\s*(?:and\s+)?(?:then\s+)?|\s+(?:and\s+)?then\s+|\s+and\s+|\s+[—–-]\s+`)
	goalListMark       = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)]?)?\s*$`)
	goalListLead       = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)])\s+`)
	goalTrailingMark   = regexp.MustCompile(`[\r\n]+\s*(?:[-*•]|\d+[.)])\s*$`)
	goalOrderConnector = regexp.MustCompile(`(?i)^(?:also|next|first|finally|afterwards|after that|once saved|when saved)[,: ]+`)

	// goalOrder is a clause that can only be an order about the goal just named.
	goalOrder = regexp.MustCompile(`(?i)^(?:` +
		`(?:make|create|prepare|write|draft|add|open|generate|give me)\s+(?:(?:just|only|exactly|one|two|three|four|five|\d+|single|separate|small|new|a|an|the)\s+)*tasks?(?:\s+(?:for|from|out\s+of)\s+(?:it|this|that|the\s+goal|this\s+goal))?` +
		`|(?:break|split)\s+(?:it|this|the\s+goal)\s+(?:up\s+)?(?:in)?to\s+(?:(?:one|two|three|four|five|\d+|small|separate)\s+)*tasks?` +
		`|(?:build|rebuild|implement|review|merge|integrate|deliver|plan|start|check|verify)\s+(?:it|this|that|them|both|all|everything|(?:the|this|that|each|every)\s+(?:tasks?|goal|run)|(?:task\s+)?order-\d+)` +
		`)(?:\s+(?:again|at\s+once|right\s+away|for\s+me|(?:with|using)\s+(?:` + goalOrderProviders + `)))?$`)

	// goalOrderHint is a sentence that may be an order: it starts as one and
	// names Marshal's work, but says more than the closed form.
	goalOrderHint = regexp.MustCompile(`(?i)^(?:(?:do not|don't|don’t|never)\s+)?(?:` +
		`(?:build|rebuild|implement|review|merge|integrate|deliver|dispatch|start|launch|run|plan|drop|close|test|check|verify)\b.*\b(?:it|them|this|tasks?|orders?|order-\d+|workers?|goal|architecture|` + goalOrderProviders + `)\b` +
		`|(?:make|create|prepare|write|draft|add|open|generate|give|split|break|assign|send|have|let|ask|get|tell)\b.*\b(?:tasks?|orders?|workers?|` + goalOrderProviders + `)\b` +
		`|use\b.*\b(?:workers?|` + goalOrderProviders + `)\b` +
		`|(?:make|draw|draft|prepare)\s+(?:the|an?)\s+(?:plan|architecture)\b)`)
)

// splitGoalOrders reads "save the goal: …". orders says that the message also
// holds orders, or may; goal is then the goal's own words, or "" when they
// cannot be told apart from the orders with confidence.
func splitGoalOrders(text string) (goal string, orders bool) {
	m := sentenceGoal.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return "", false
	}
	body := strings.TrimSpace(m[1])
	first, clear := -1, true
	for i, part := range goalSentences(body) {
		sentence := body[part[0]:part[1]]
		if goalListMark.MatchString(sentence) {
			continue
		}
		switch {
		case i > 0 && isGoalOrder(sentence):
			if first < 0 {
				first = part[0]
			}
		case first >= 0:
			// More of the goal, or a condition, behind an order.
			clear = false
		case i > 0 && goalOrderHint.MatchString(goalOrderWords(sentence)), hasOrderClause(sentence):
			orders, clear = true, false
		}
	}
	if first < 0 {
		return "", orders
	}
	goal = strings.TrimSpace(body[:first])
	goal = strings.TrimRight(goalTrailingMark.ReplaceAllString(goal, ""), "; \t\r\n")
	if !clear || goal == "" || utf8.RuneCountInString(goal) > webboard.SayMax {
		return "", true
	}
	return goal, true
}

// goalSentences is the byte range of every sentence, quoted text kept whole.
func goalSentences(text string) [][2]int {
	quoted := quotedRanges(text)
	var parts [][2]int
	start := 0
	for _, at := range goalSentenceBreak.FindAllStringIndex(text, -1) {
		inside := false
		for _, q := range quoted {
			inside = inside || at[0] > q[0] && at[0] < q[1]
		}
		if inside {
			continue
		}
		parts = append(parts, [2]int{start, at[0]})
		start = at[1]
	}
	return append(parts, [2]int{start, len(text)})
}

// quotedRanges finds quotations that are closed: a lone mark, as in 5", quotes
// nothing.
func quotedRanges(text string) [][2]int {
	closing := map[rune]string{'"': `"`, '`': "`", '“': "”", '«': "»"}
	var ranges [][2]int
	end := 0
	for i, r := range text {
		mark, opens := closing[r]
		if !opens || i < end {
			continue
		}
		from := i + utf8.RuneLen(r)
		if n := strings.Index(text[from:], mark); n >= 0 {
			end = from + n + len(mark)
			ranges = append(ranges, [2]int{i, end})
		}
	}
	return ranges
}

func goalOrderWords(sentence string) string {
	s := goalListLead.ReplaceAllString(sentence, "")
	for {
		before := s
		s = goalOrderConnector.ReplaceAllString(normalizeChatSentence(s), "")
		if s == before {
			return s
		}
	}
}

func isGoalOrderClause(clause string) bool {
	clause = goalOrderWords(clause)
	if goalOrder.MatchString(clause) {
		return true
	}
	// The other Manual steps in their own words, such as "draw the
	// architecture". A step with a task name is no proof: "build examples".
	s, ok := parseManualSentence(clause)
	return ok && s.op != "manual/goal" && s.task == ""
}

// isGoalOrder reports whether the whole sentence is orders.
func isGoalOrder(sentence string) bool {
	for _, clause := range goalClauseBreak.Split(goalOrderWords(sentence), -1) {
		if !isGoalOrderClause(clause) {
			return false
		}
	}
	return true
}

// hasOrderClause finds an order hung on a sentence: "a tide command, then
// build it".
func hasOrderClause(sentence string) bool {
	clauses := goalClauseBreak.Split(sentence, -1)
	for _, clause := range clauses[1:] {
		if isGoalOrderClause(clause) {
			return true
		}
	}
	return false
}

// goalOrdersMessage handles "save the goal: …" with orders behind it. The
// goal is saved here, before the Marshal can act on the orders; the caller
// then sends the whole message on to the Marshal. ours is false when the text
// is no such message. An error means that nothing was saved and nothing may
// be sent.
func (w *Workspace) goalOrdersMessage(ctx context.Context, text string) (ours bool, err error) {
	goal, orders := splitGoalOrders(text)
	if !orders {
		return false, nil
	}
	if goal == "" || w.runtime == nil || w.store == nil {
		return true, nil
	}
	if manual, err := w.manualMode(ctx); err != nil || !manual {
		return true, err
	}
	current, err := w.manualGoal(ctx)
	switch {
	case err == nil && current.ID != "":
		if goal == current.DesiredOutcome || goal == current.OriginalRequest {
			return true, nil // saved already, for example when the message is sent again
		}
		return true, plainSentence("The project already has a goal, so this one was not saved and the orders after it were not sent.\nChange the goal with /goal <sentence>, or give the orders without “save the goal”.", model.ErrGoalConflict)
	case err != nil && !errors.Is(err, model.ErrGoalNotFound):
		return true, plainSentence("The current goal could not be read, so nothing was saved or sent: "+err.Error(), err)
	}
	if _, err := w.manualPlanningCommand(ctx, "goal", goal, nil); err != nil {
		return true, plainSentence("The goal was not saved, so the orders after it were not sent: "+err.Error(), err)
	}
	line := RedactContent("Goal saved: "+goal, w.GetUIState().KnownSecrets)
	w.recordActivityFrom(ctx, line)
	w.noteSavedGoal(text, line+"\nOnly the goal was saved. The rest of your message is for the Marshal, who gets all of it.")
	return true, nil
}

// noteSavedGoal says under the owner's message what was saved from it. The
// Console shows only what was said since that message, and the Board's line and
// the Web draw the message after the goal was saved: then the note waits for it.
func (w *Workspace) noteSavedGoal(text, line string) {
	w.chat.mu.Lock()
	entries := w.chat.view.Entries()
	n := len(entries)
	drawn := n > 0 && entries[n-1].Role == chat.You && strings.TrimSpace(entries[n-1].Text) == strings.TrimSpace(text)
	w.chat.savedGoal = savedGoalNote{}
	if !drawn {
		w.chat.savedGoal = savedGoalNote{message: strings.TrimSpace(cleanBoard(text)), line: line}
	}
	w.chat.mu.Unlock()
	if drawn {
		w.chatNote(chat.Note, line)
	}
}

// savedGoalNote is a note that waits for its message to be drawn.
type savedGoalNote struct{ message, line string }

// drawSavedGoalLocked adds the note under the message that has just been drawn.
func (w *Workspace) drawSavedGoalLocked(message string, at time.Time) {
	note := w.chat.savedGoal
	if note.line == "" || note.message != message {
		return
	}
	w.chat.savedGoal = savedGoalNote{}
	w.chat.view.Append(chat.Entry{Role: chat.Note, At: at, Text: note.line})
}
