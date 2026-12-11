package tui

import (
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// marshalSaid is the final text of the Marshal's last chat turn: assistant
// prose only (never a tool call or a tool's output), scrubbed of secrets.
// Answered is set once the owner (or the Board) wrote in the chat after it.
type marshalSaid struct {
	text     string
	at       time.Time
	answered bool
}

// noteMarshalSaid keeps the bound Marshal conversation's last turn. It is
// called by the consumer of the bound live Marshal chat only (the same one
// that reads its proposals), with a transcript or a batch of new messages:
// a batch with no prose keeps what was there.
func (w *Workspace) noteMarshalSaid(tr importer.SessionTranscript) {
	lastSaid, lastAsked := -1, -1
	for i, m := range tr.Messages {
		if m.Kind != importer.MessageKindText || strings.TrimSpace(m.Content) == "" {
			continue
		}
		switch m.Role {
		case "assistant":
			if prose := marshalProse(m.Content); prose != "" {
				lastSaid = i
			}
		case "user":
			lastAsked = i
		}
	}
	switch {
	case lastSaid >= 0 && lastSaid > lastAsked:
		m := tr.Messages[lastSaid]
		w.noteMarshalText(m.Content, m.Timestamp)
	case lastAsked >= 0:
		w.markMarshalAnswered()
	}
}

// noteMarshalText keeps text as the Marshal's last turn (the native chat
// calls it with each final text segment). A text seen before keeps its
// first time and its answered state, so polling the same history does not
// move it.
func (w *Workspace) noteMarshalText(text string, at time.Time) {
	prose := marshalProse(text)
	if prose == "" {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	next := &marshalSaid{text: prose, at: at}
	for {
		prev := w.marshalSaid.Load()
		if prev != nil && (prev.text == prose || at.Before(prev.at)) {
			return
		}
		if w.marshalSaid.CompareAndSwap(prev, next) {
			return
		}
	}
}

// markMarshalAnswered notes that someone wrote in the chat after the
// Marshal's last turn: the owner, or the Board on the owner's behalf.
func (w *Workspace) markMarshalAnswered() {
	for {
		prev := w.marshalSaid.Load()
		if prev == nil || prev.answered {
			return
		}
		next := *prev
		next.answered = true
		if w.marshalSaid.CompareAndSwap(prev, &next) {
			return
		}
	}
}

// marshalProse is an assistant message as the owner may read it: proposal
// protocol lines out, the Marshal protocol and every secret the detectors
// know redacted.
func marshalProse(text string) string {
	var keep []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "MARSHAL_PROPOSAL") {
			continue
		}
		keep = append(keep, line)
	}
	out := strings.TrimSpace(strings.Join(keep, "\n"))
	if out == "" {
		return ""
	}
	return redaction.RedactAll(RedactContent(out, nil))
}

// nativeChatAsked is chatAskedNow for the in-process (native) chat, which
// has no pane for the monitor to read: no turn is running and the
// Marshal's last turn, not answered yet, ends with a question to the owner.
func (w *Workspace) nativeChatAsked() bool {
	w.chat.mu.Lock()
	idle := w.chat.tr != nil && !w.chat.view.Thinking()
	w.chat.mu.Unlock()
	if !idle {
		return false
	}
	s := w.marshalSaid.Load()
	return s != nil && !s.answered && endsWithQuestion(s.text)
}

// endsWithQuestion reports whether the text's last line asks something.
func endsWithQuestion(text string) bool {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	last := strings.TrimRight(strings.TrimSpace(lines[len(lines)-1]), "*_`) ")
	return strings.HasSuffix(last, "?")
}

// collectV2MarshalSays fills b.MarshalSays from the last turn kept.
func (w *Workspace) collectV2MarshalSays(b *vm.Board) {
	if s := w.marshalSaid.Load(); s != nil {
		goal := w.GetUIState().Goal
		if !b.NowLine.ChatAsked && s.at.Before(goalStartedAt(goal)) {
			return
		}
		if b.LastRun && !b.NowLine.ChatAsked {
			for _, event := range b.Activity {
				if event.Kind == "merge" && strings.HasPrefix(event.Text, "run closed") && s.at.Before(event.At) {
					return
				}
			}
		}
		b.MarshalSays = vm.MarshalSays{Text: s.text, At: s.at, Answered: s.answered}
	}
}
