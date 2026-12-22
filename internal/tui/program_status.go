package tui

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// This file is what Marshal tells the terminal it runs in: the title of its
// tab, the state of the program (OSC 7501) and a notice of the terminal itself
// (OSC 9). The words are Marshal's own and a count; no task, message or path
// is ever in the title or the state.

const (
	// The old title is kept on the terminal's own stack. One without a stack
	// goes back to its default by the empty title.
	titleKeep = "\x1b[22;0t"
	titleBack = "\x1b]7501;state=clear\x1b\\\x1b]0;\x07\x1b[23;0t"
)

// programState is what the terminal is told.
type programState struct {
	title string // without " · Marshal"; empty when there is nothing to say
	needs bool   // something waits for the owner
	state string // idle, working, blocked, done or error, as OSC 7501 names them
	kind  string // for blocked: permission or question
}

// ownerAttention is what waits for the owner in this frame, nil for nothing.
// Right after a step a frame can still name the owner while its own words say
// that nothing waits; the Web Board leaves that out too.
func ownerAttention(b vm.Board, c vm.Console) *vm.Attention {
	a := c.Attention
	if a == nil {
		return nil
	}
	words := ""
	switch a.Kind {
	case vm.AttentionChat:
		words = firstNonEmpty(b.NowLine.ChatPrompt, b.NowLine.FromYou)
	case vm.AttentionOwner:
		words = b.NowLine.FromYou
	case vm.AttentionInbox:
		words = b.Inbox.Next
		if len(b.Inbox.Lines) > 0 {
			words = b.Inbox.Lines[0]
		}
	default:
		return a
	}
	if words == "" && a.Kind != vm.AttentionInbox && b.Waiting != nil {
		words = b.Waiting.Label
	}
	words = strings.TrimSuffix(strings.TrimSpace(words), ".")
	if strings.EqualFold(words, "nothing") || words == "" && b.OwnerTurn == nil {
		return nil
	}
	return a
}

// programStateOf has the words of the browser tab, and also says how the last
// run ended while nothing else goes on.
func programStateOf(b vm.Board) programState {
	c := vm.ProjectConsole(b)
	if a := ownerAttention(b, c); a != nil {
		s := programState{title: "Needs you", needs: true, state: "blocked", kind: "question"}
		if n, exact := a.Waiting(); exact {
			s.title = fmt.Sprintf("%d %s you", n, pickWord(n, "needs", "need"))
		}
		if a.Kind == vm.AttentionApproval {
			s.kind = "permission"
		}
		return s
	}
	turn := b.Marshal.Turn
	switch {
	case c.Run == vm.RunPlanning, c.Run == vm.RunWorking, turn != nil && !turn.StartedAt.IsZero() && turn.EndedAt.IsZero():
		return programState{title: "Working", state: "working"}
	case c.Run == vm.RunDoneChecked, c.Run == vm.RunDoneUnchecked:
		return programState{title: "Done", state: "done"}
	case c.Run == vm.RunFailed:
		return programState{title: "Failed", state: "error"}
	}
	return programState{state: "idle"}
}

// newDecisions is how many things wait, for the notice that one more does.
// It is 0 for what is no news to the owner: a step of the setup, and the
// questions that stand beside a finished run.
func newDecisions(b vm.Board) (n int, exact bool) {
	c := vm.ProjectConsole(b)
	a := ownerAttention(b, c)
	if a == nil || c.Run == vm.RunDoneChecked || c.Run == vm.RunDoneUnchecked {
		return 0, true
	}
	switch a.Kind {
	case vm.AttentionDecision:
		if d := b.Decision; d != nil && (d.Kind == "next" || d.Kind == "old-workers" || d.Kind == "imported-memories") {
			return 0, true
		}
	case vm.AttentionChat, vm.AttentionApproval:
	default:
		return 0, true
	}
	return a.Waiting()
}

// titleText is the whole title. Only a terminal with a UTF-8 locale gets the
// two signs that are not ASCII.
func (s programState) titleText(unicode bool) string {
	text := "Marshal"
	if s.title != "" {
		text = s.title + " · " + text
	}
	if s.needs {
		text = "● " + text
	}
	if !unicode {
		text = strings.NewReplacer("●", "*", "·", "-").Replace(text)
	}
	return text
}

// report is the state as OSC 7501 carries it.
func (s programState) report() string {
	out := "state=" + s.state
	if s.kind != "" {
		out += ":kind=" + s.kind
	}
	out += ":app=marshal"
	if s.needs {
		out += ":msg=" + base64.StdEncoding.EncodeToString([]byte(s.title))
	}
	return "\x1b]7501;" + out + "\x1b\\"
}

// showProgram tells the terminal the state, once per change. It says nothing
// while Marshal is not on the screen: the terminal was given back or lent to
// another program then, which has its own title.
func (t *Terminal) showProgram(s programState) {
	if t == nil || !t.IsTerminal() || t.outFd < 0 || !term.IsTerminal(t.outFd) {
		return
	}
	switch os.Getenv("TERM") {
	case "", "dumb", "linux":
		return // no title there, and an unknown sequence can be drawn as text
	}
	// GNU screen cuts a title inside a character.
	out := "\x1b]0;" + s.titleText(IsUTF8() && os.Getenv("STY") == "") + "\x07" + s.report()
	t.mu.Lock()
	if t.modes&modeAltScreen == 0 || t.modes&modeTitle != 0 && t.told == out {
		t.mu.Unlock()
		return
	}
	first := t.modes&modeTitle == 0
	// It counts as on before its bytes are written, as every mode does.
	t.modes |= modeTitle
	t.told = out
	t.mu.Unlock()
	if first {
		out = titleKeep + out
	}
	_, _ = t.out.Write([]byte(out))
}

// showsNotices reports whether the terminal described by the environment is
// known to turn OSC 9 into a notice. Inside a multiplexer the sequence may not
// get through, and nothing says whether it did.
func showsNotices(getenv func(string) string) bool {
	name := getenv("TERM")
	if getenv("TMUX") != "" || getenv("STY") != "" || getenv("ZELLIJ") != "" || strings.HasPrefix(name, "tmux") || strings.HasPrefix(name, "screen") {
		return false
	}
	switch getenv("TERM_PROGRAM") {
	case "iTerm.app", "WezTerm", "ghostty", "WarpTerminal":
		return true
	}
	return name == "xterm-kitty" || name == "xterm-ghostty"
}

// notice lets the terminal itself raise a notice. false means that it was not
// asked, so another way is needed.
func (t *Terminal) notice(text string) bool {
	if t == nil || !t.IsTerminal() || t.outFd < 0 || !term.IsTerminal(t.outFd) || !showsNotices(os.Getenv) {
		return false
	}
	t.mu.Lock()
	shown := t.modes&modeAltScreen != 0
	t.mu.Unlock()
	if !shown {
		return false
	}
	// The smallest limit of the known terminals is 255 bytes.
	text = chattransport.OneLine(text, 200)
	for len(text) > 255 {
		text = chattransport.OneLine(text, len([]rune(text))-1)
	}
	_, err := t.out.Write([]byte("\x1b]9;" + text + "\x07"))
	return err == nil
}

// leavingWait bounds what leaving asks the host.
const leavingWait = time.Second

// leavingNote is what stays in the terminal after Marshal left it: which
// conversation it was, whether work goes on, and how to come back. It is read
// before the workspace closes.
func (w *Workspace) leavingNote() string {
	if w.terminal != nil && w.terminal.ended != nil && w.terminal.ended.Err() != nil {
		return leavingText("", w.guestWindow(), false, true) // told to end; nothing is asked
	}
	ctx, cancel := context.WithTimeout(context.Background(), leavingWait)
	defer cancel()
	guest, working, unknown := w.guestWindow(), false, false
	if guest {
		working, _, unknown = w.workInHost(ctx)
	}
	return leavingText(w.conversationName(ctx), guest, working || w.attn.replying(), unknown)
}

// leavingText puts the note in words. guest is a window whose Marshal lives on
// in another process.
func leavingText(name string, guest, working, unknown bool) string {
	var lines []string
	if name != "" {
		lines = append(lines, "Conversation: "+name)
	}
	switch {
	case !guest:
		lines = append(lines, "Marshal is closed. Nothing goes on in the background.")
	case working || unknown:
		lines = append(lines, "You left Marshal. Nothing was stopped: running work goes on in the background.")
	default:
		lines = append(lines, "You left Marshal. Nothing was stopped, and no work is running.")
	}
	if name != "" {
		lines = append(lines, "Run marshal in this folder to continue it.")
	} else {
		lines = append(lines, "Run marshal in this folder to come back.")
	}
	return strings.Join(lines, "\n")
}

// conversationName is the name /sessions shows for the open conversation, ""
// when there is none or the host does not say. It stays in the terminal after
// Marshal has gone, so secrets and addresses are masked.
func (w *Workspace) conversationName(ctx context.Context) string {
	open := loadChatBinding(w.providerRoot()).Conversation
	if open == "" {
		return ""
	}
	reply, err := w.sessionOperation(ctx, "", control.ListSessions{})
	if err != nil || reply.Sessions == nil {
		return ""
	}
	for _, s := range reply.Sessions.Sessions {
		if string(s.Session) == open && s.Title != "" {
			return chattransport.OneLine(redaction.Private(conversationTitle(s)), 80)
		}
	}
	return ""
}
