package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// The words of a question or a line that a click answers. They are painted as a
// part of the text, which is wrapped to the window, so their places are read
// from the finished frame. They hold no space, so that no line breaks in one.
const (
	yesWord    = "[Yes]"
	noWord     = "[No]"
	yesNoWords = yesWord + " " + noWord
	leaveWord  = "[Leave]"
	stayWord   = "[Stay]"
	sendWord   = "[Send]"
	cancelWord = "[Cancel]"
)

// clickCall is what a painted place may start. It is set in init, because the
// painters are a part of the package's initial values and the handlers read those.
var clickCall struct {
	command         func(*Workspace, context.Context, string)
	terminal        func(*Workspace, context.Context, KeyEvent) bool
	quit, step, ask func(*Workspace, context.Context, KeyEvent)
	panel           func(*consolePanels, context.Context, console.PanelPlace)
	answer          func(*Workspace, KeyEvent)
	way             func(*Workspace, context.Context, way)
	action          func(*Workspace, context.Context, *consoleStatus, PaletteAction)
}

func init() {
	clickCall.command = (*Workspace).runCommand
	clickCall.way = (*Workspace).pressWay
	clickCall.action = (*Workspace).pressAction
	clickCall.terminal = (*Workspace).handleTerminalKey
	clickCall.quit = func(w *Workspace, ctx context.Context, key KeyEvent) { w.handleQuitAskKey(ctx, key) }
	clickCall.step = func(w *Workspace, ctx context.Context, key KeyEvent) { w.handlePaletteStopKey(ctx, key) }
	clickCall.panel = (*consolePanels).click
	clickCall.answer = func(w *Workspace, key KeyEvent) { w.handleBoardAnswerKey(key) }
	clickCall.ask = func(w *Workspace, _ context.Context, key KeyEvent) { w.handleKeyAsk(key) }
}

// clickWord is a word of the frame and the key a click on it sends.
type clickWord struct {
	text, id string
	key      KeyEvent
	to       func(context.Context, KeyEvent)
	free     bool // it decides nothing
}

// wordHits finds words in the painted lines. What waits stands below the
// conversation, so the lowest place of a word is the one that counts.
func wordHits(lines []string, words []clickWord) []boardHit {
	var hits []boardHit
	if len(words) == 0 {
		return nil
	}
	plain := make([]string, len(lines))
	for i, line := range lines {
		plain[i] = StripANSI(line)
	}
	for _, word := range words {
		for row := len(plain) - 1; row >= 0; row-- {
			at := strings.LastIndex(plain[row], word.text)
			if at < 0 {
				continue
			}
			x := VisibleLen(plain[row][:at])
			hits = append(hits, boardHit{kind: hitKey, row: row, x0: x, x1: x + VisibleLen(word.text), id: word.id, key: word.key, to: word.to, free: word.free})
			break
		}
	}
	return hits
}

// paintedBlock is a part of the frame that knows its own places but not where the
// frame puts it. Its hits count from its first line.
type paintedBlock struct {
	lines []string
	hits  []boardHit
}

// word adds the places of words in the lines that are drawn from row from on.
func (b *paintedBlock) word(from int, words ...clickWord) {
	for _, h := range wordHits(b.lines[from:], words) {
		h.row += from
		b.hits = append(b.hits, h)
	}
}

// place is the hits of the block where the frame shows it whole, from below. The
// block may stand at the right of something else.
func (b paintedBlock) place(frame []string) []boardHit {
	if len(b.hits) == 0 || len(b.lines) == 0 {
		return nil
	}
	for first := len(frame) - len(b.lines); first >= 0; first-- {
		if !slices.EqualFunc(frame[first:first+len(b.lines)], b.lines, func(x, y string) bool {
			return x == y || strings.HasSuffix(strings.TrimRight(StripANSI(x), " "), strings.TrimRight(StripANSI(y), " "))
		}) {
			continue
		}
		left := max(0, VisibleLen(frame[first])-VisibleLen(b.lines[0]))
		hits := slices.Clone(b.hits)
		for i := range hits {
			hits[i].row, hits[i].x0, hits[i].x1 = hits[i].row+first, hits[i].x0+left, hits[i].x1+left
		}
		return hits
	}
	return nil
}

// questionWords are the clickable answers of the question that waits now.
func (w *Workspace) questionWords() []clickWord {
	enter, esc := KeyEvent{Type: KeyEnter}, KeyEvent{Type: KeyEsc}
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		w.mu.RLock()
		arm := w.quitArm
		w.mu.RUnlock()
		id := fmt.Sprint("quit:", kind, arm.at.UnixNano())
		answer := func(ctx context.Context, key KeyEvent) {
			if now, _ := w.quitAsking(); now == kind {
				clickCall.quit(w, ctx, key)
			}
		}
		words := []clickWord{{text: stayWord, id: id + ":stay", key: esc, to: answer}}
		if kind != quitAskStop {
			words = append(words, clickWord{text: leaveWord, id: id + ":leave", key: enter, to: answer})
		}
		return words
	}
	yesNo := func(id string, answer func(context.Context, KeyEvent)) []clickWord {
		return []clickWord{{text: yesWord, id: id + ":yes", key: enter, to: answer}, {text: noWord, id: id + ":no", key: esc, to: answer}}
	}
	// The order is waitingQuestion's.
	switch {
	case w.stopQuestionOpen(time.Now()):
		seq := w.stopAskSeq
		return yesNo(fmt.Sprint("stop:", seq), func(ctx context.Context, key KeyEvent) {
			if !w.stopQuestionOpen(time.Now()) || w.stopAskSeq != seq {
				return
			}
			w.stopAsk.Store(false)
			if key.Type == KeyEnter {
				clickCall.command(w, ctx, "/stop")
			} else {
				w.setOutput("Still here. Nothing was stopped.", false)
			}
		})
	case w.typing.ask != nil:
		ask := w.typing.ask
		return yesNo(fmt.Sprintf("ask:%p", ask), func(ctx context.Context, key KeyEvent) {
			if w.typing.ask == ask {
				clickCall.ask(w, ctx, key)
			}
		})
	case w.paletteStop.command != "":
		stop := w.paletteStop
		return yesNo(fmt.Sprint("step:", stop.command, stop.arm.at.UnixNano()), func(ctx context.Context, key KeyEvent) {
			if w.paletteStop == stop {
				clickCall.step(w, ctx, key)
			}
		})
	}
	return nil
}

// noteCommand is the start of the command whose note the owner writes in the
// Board's message box, "" while there is none.
func (w *Workspace) noteCommand() (command, note string) {
	text := w.composer.Text()
	rest, ok := strings.CutPrefix(text, "/marshal return ")
	task, note, more := strings.Cut(rest, " ")
	if !ok || !more || task == "" {
		return "", ""
	}
	return "/marshal return " + task, strings.TrimSpace(note)
}

// noteLine says what to write and offers to send it.
func (w *Workspace) noteLine() string {
	command, _ := w.noteCommand()
	if command == "" || w.nativeChatFocused() {
		return ""
	}
	return "Write what should change in " + cleanBoard(strings.TrimPrefix(command, "/marshal return ")) + ", then " + sendWord + " or Enter. " + cancelWord
}

func (w *Workspace) noteWords() []clickWord {
	if w.noteLine() == "" {
		return nil
	}
	return []clickWord{
		{text: sendWord, id: "note:send", to: func(ctx context.Context, _ KeyEvent) {
			command, note := w.noteCommand()
			switch {
			case command == "":
			case note == "":
				w.setOutput("Write what should change first, then send it.", false)
			default:
				clickCall.terminal(w, ctx, KeyEvent{Type: KeyEnter})
			}
		}},
		{text: cancelWord, id: "note:cancel", to: func(context.Context, KeyEvent) {
			if command, _ := w.noteCommand(); command != "" {
				w.composer.SetText("")
				w.say.open.Store(false)
				w.setOutput(boardTakenBackNote, false)
			}
		}},
	}
}
