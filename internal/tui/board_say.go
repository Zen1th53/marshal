package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// What the operator types on the Board without a leading "/" is said to the
// Marshal: it reaches the docked chat as their own message, so talking to
// the Marshal never needs a pane switch. The native chat takes it as a user
// turn. The tmux chat is a provider CLI MARSHAL does not own, so the message
// is typed into it only while it sits idle at an empty prompt; while the
// Marshal is busy it waits in a queue, and the Board says so. "Busy" is not
// always the Marshal working: the CLI may sit on a question only the owner
// can answer (trust this folder, allow this step), or end a turn on a
// network error and wait for nothing. The deliverer reads the same pane
// captures it already takes to tell those apart, so the Board says what is
// waiting for whom, and uncertain turns are retained without automatic replay.

// sayEcho is one message as Activity shows it.
type sayEcho struct {
	id     int
	turnID string
	At     time.Time
	Text   string
	State  string // sending, queued, sent, not sent
	Why    string // for not sent: the reason
	// Runtime marks a message Marshal wrote itself (a notice or a nudge),
	// never typed by the owner: Activity labels it as from the runtime.
	Runtime bool
}

const (
	saySending = "sending"
	sayQueued  = "queued"
	saySent    = "sent"
	sayFailed  = "not sent"
)

// sayState is the queue of messages for the tmux chat and their echoes.
type sayState struct {
	// open is set while the Board's composer takes a message: s opens it,
	// so a sentence's first letter is never read as a Board key; Enter
	// sends, Esc closes.
	open    atomic.Bool
	mu      sync.Mutex
	echo    []sayEcho // newest first, bounded by sayEchoes
	pending []sayItem // oldest first
	running bool      // a deliverSaid goroutine owns pending
	next    int       // last message id
}

type sayItem struct {
	messageID  string
	outboxPath string
	id         int
	text       string
	at         time.Time
	runtime    bool
	delivery   context.Context
}

// sayEchoes is how many messages Activity remembers.
const sayEchoes = 4

// Seams for tests: how long a queued message waits for the chat, how often
// the chat is looked at, and how long a frame must hold still to be idle.
var (
	sayGiveUp = 10 * time.Minute
	sayPoll   = 700 * time.Millisecond
	saySettle = 250 * time.Millisecond
	// sayTurnSettle is how long after a message is typed an idle chat that
	// was never seen busy counts as having answered it: a fast turn can
	// start and end between two looks.
	sayTurnSettle = 1500 * time.Millisecond
	// sayTrustSettle is how long the chat must stay idle, after it showed a
	// trust prompt, before a queued message is typed. Once the folder is
	// trusted the CLI draws its input box and only then submits its own
	// opening turn; a message pasted in that gap is swallowed by it.
	sayTrustSettle = 4 * time.Second
)

// sayWatch is a message Marshal typed into the tmux chat whose turn has not
// been seen to end yet. The deliverer keeps looking at the chat until it
// does, so a turn ending in a provider error is reported without resending.
type sayWatch struct {
	item    sayItem
	before  string    // the plain frame just before it was typed
	at      time.Time // when it was typed
	started bool      // the chat was seen not idle since
}

// composing reports whether the composer has the keyboard: it holds text,
// or s opened it for a message to the Marshal.
func (w *Workspace) composing() bool {
	return w.composer.Text() != "" || w.say.open.Load()
}

// openSay opens the Board's composer for a message to the Marshal.
func (w *Workspace) openSay() {
	w.say.open.Store(true)
	w.closeCompletion()
}

// noCodingCLI reports whether the machine was read and holds no coding CLI.
func (w *Workspace) noCodingCLI() bool {
	installed := w.installedProviders()
	if installed == nil {
		return false
	}
	for _, ok := range installed {
		if ok {
			return false
		}
	}
	return true
}

// sayEchoList is the echoes for a paint, newest first.
func (w *Workspace) sayEchoList() []sayEcho {
	w.say.mu.Lock()
	defer w.say.mu.Unlock()
	return append([]sayEcho(nil), w.say.echo...)
}

// sayNote adds or replaces the echo of message e.id and repaints.
func (w *Workspace) sayNote(e sayEcho) {
	if e.Runtime {
		e.Text = nativeChatVisibleText(e.Text)
	}
	w.say.mu.Lock()
	i := slices.IndexFunc(w.say.echo, func(have sayEcho) bool { return have.id == e.id })
	if i >= 0 {
		w.say.echo[i] = e
	} else {
		w.say.echo = append([]sayEcho{e}, w.say.echo...)
		w.say.echo = w.say.echo[:min(len(w.say.echo), sayEchoes)]
	}
	w.say.mu.Unlock()
	w.requestRepaint()
}

// sayToMarshal sends text to the Marshal chat as the operator's message.
func (w *Workspace) sayToMarshal(ctx context.Context, text string) int {
	return w.sayAs(ctx, text, false)
}

// noticeToMarshal sends a message the runtime wrote itself (not the
// owner's words) through the same path; Activity and the docked chat label
// it as from the runtime, never as "you". In the default edition's Manual
// mode nothing is sent: the chat is the owner's own CLI, and a turn the
// runtime types there would read as his (in the provider's terminal every
// turn counts as the owner's). The Activity, the Board and the Marshal's
// inbox carry the information instead.
func (w *Workspace) noticeToMarshal(ctx context.Context, text string) {
	if w.manualChatFree(ctx) {
		return
	}
	_ = w.sayAs(ctx, text, true)
}

// ownerNoticeToMarshal forwards something the owner just asked for on
// another surface (the architecture page) to the Marshal chat, worded by
// the runtime, and reports whether it was sent. The docked chat shows it as
// a note from the runtime, in every mode. In the default edition's Manual
// mode it is never typed into the provider's own terminal: there every turn
// reads as the owner's, and this one is not his words. The Marshal's inbox
// already holds the request; the caller tells the owner that the Marshal
// reads it when he next speaks to it.
func (w *Workspace) ownerNoticeToMarshal(ctx context.Context, text string) bool {
	if w.manualChatFree(ctx) && !w.nativeChatShown() {
		return false
	}
	return w.sayAs(ctx, text, true) != 0
}

// manualNotTypedNote is what the owner is told when a request he made on
// another surface was left in the Marshal's inbox instead of being typed
// into his Manual chat.
func manualNotTypedNote(what string) string {
	return what + " waits in the Marshal's inbox. To have it picked up now, say \"read your inbox\" in the Marshal chat."
}

// sayAs returns the message's echo id, 0 when nothing was taken.
func (w *Workspace) sayAs(ctx context.Context, text string, runtime bool) int {
	text = strings.TrimSpace(cleanBoard(text))
	if text == "" {
		return 0
	}
	turn := chattransport.NewTurn(text)
	turn.Owner = !runtime
	return w.sayTurn(ctx, turn, nil)
}

// sayTurn can bind a request notice to the lifetime of the waiting request.
// Ordinary owner messages and notices stay in the workspace queue.
func (w *Workspace) sayTurn(ctx context.Context, turn chattransport.Turn, delivery context.Context) int {
	if delivery != nil && delivery.Err() != nil {
		return 0
	}
	text, runtime := turn.Text, !turn.Owner
	w.say.mu.Lock()
	w.say.next++
	id := w.say.next
	w.say.mu.Unlock()
	now := time.Now()
	echo := sayEcho{id: id, turnID: turn.ID, At: now, Text: text, State: saySending, Runtime: runtime}
	role := chat.You
	if runtime {
		role = chat.Note
	}

	// A runtime notice is not a chat message: it is one Activity line. Only a
	// notice whose line was really written stays out of the chat.
	folded := runtime && w.noticeActivity(text)
	w.chat.mu.Lock()
	tr := w.chat.tr
	if tr != nil {
		w.chat.view.ScrollEnd()
		if !folded {
			visible := text
			if runtime {
				visible = nativeChatVisibleText(text)
			}
			w.chat.view.Append(chat.Entry{Role: role, At: now, Text: visible})
		}
		w.chat.view.SetThinking(true)
	}
	w.chat.mu.Unlock()
	if !runtime {
		w.markMarshalAnswered()
	}
	// Once taken, a message belongs to the workspace, not to the caller:
	// a caller that hands over a short-lived context (a background task
	// that ends as soon as the message is queued) must not stop it from
	// being sent.
	bg := w.workers.context()
	if tr != nil {
		if runtime && w.holdNativeNotice(ctx, turn, delivery) {
			// Sent when the running turn ends (releaseHeldNotice); it
			// stays "sending" until then.
			w.sayNote(echo)
			return id
		}
		if durable, ok := tr.(*chattransport.Durable); ok && w.executionHost == nil {
			if err := durable.Prepare(turn); err != nil {
				echo.State, echo.Why = sayFailed, err.Error()
				w.nativeChatSendFailed(tr)
				w.sayNote(echo)
				if !runtime {
					w.composer.SetText(text)
					w.say.open.Store(true)
				}
				w.memoryAnswer(err.Error(), true)
				return id
			}
		}
		if turn.Owner {
			w.confirmRequirementsFromChat(text, now)
		}
		echo.State = saySent
		w.sayNote(echo)
		w.startBackground(bg, func(ctx context.Context) {
			if delivery != nil && delivery.Err() != nil {
				return
			}
			if err := w.sendNativeTurn(ctx, tr, turn); err != nil {
				w.nativeChatSendFailed(tr)
				if turn.Owner {
					w.restoreStructuredTurn(turn, err.Error())
				} else {
					echo.State, echo.Why = sayFailed, err.Error()
					w.sayNote(echo)
				}
				w.memoryAnswer(sayWhose(runtime, "The Marshal chat did not take your message: ", "The Marshal chat did not take Marshal's notice: ")+err.Error(), true)
			}
		})
		return id
	}
	if w.sayPane() == "" {
		echo.State, echo.Why = sayFailed, "no Marshal chat is open"
		w.sayNote(echo)
		if runtime {
			// Nothing the owner typed is lost: the notice is not theirs.
			return id
		}
		if w.noCodingCLI() {
			// An open line hides the footer's answer, so the line stays
			// closed and the footer says why nothing was sent.
			w.memoryAnswer(noProviderHead+" Nothing was sent.", true)
			return id
		}
		// The text goes back in the composer: nothing typed is lost.
		w.composer.SetText(text)
		w.say.open.Store(true)
		why := "no Marshal chat is open; /marshal chat starts one"
		if p := w.marshalStartWhy.Load(); p != nil && *p != "" {
			why = *p
		}
		notSent := "Not sent: the Marshal chat is not running (" + why + ")"
		w.setOutput(notSent+". Your text is back in the line below for a retry.", true)
		return id
	}
	outboxPath := ""
	if !runtime {
		var err error
		outboxPath, err = savePasteIntent(w.providerRoot(), turn)
		if err != nil {
			echo.State, echo.Why = sayFailed, err.Error()
			w.sayNote(echo)
			w.composer.SetText(text)
			w.say.open.Store(true)
			w.memoryAnswer("Chat outbox could not save your message: "+err.Error(), true)
			return id
		}
		w.confirmRequirementsFromChat(text, now)
	}
	w.sayNote(echo)
	w.say.mu.Lock()
	w.say.pending = append(w.say.pending, sayItem{id: id, messageID: turn.ID, outboxPath: outboxPath, text: text, at: now, runtime: runtime, delivery: delivery})
	start := !w.say.running
	w.say.running = true
	w.say.mu.Unlock()
	if start && !w.startBackground(bg, w.deliverSaid) {
		w.say.mu.Lock()
		w.say.running = false
		w.say.mu.Unlock()
	}
	return id
}

// noticeActivity records the one Activity line a runtime notice becomes in
// place of a chat message, and reports whether a line was written. The
// Marshal still receives the full turn; only the owner's view is one line.
func (w *Workspace) noticeActivity(text string) bool {
	line := strings.TrimSpace(chattransport.OneLine(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(nativeChatVisibleText(text)), strings.TrimSpace(marshalNotePrefix))), 160))
	if line == "" {
		return false
	}
	w.RecordActivity("Told the Marshal: " + line)
	return true
}

// sayPane is the tmux chat's pane, or "" with no tmux chat.
func (w *Workspace) sayPane() string {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil && a.state != "failed" && a.state != "restarting" && isPaneID(a.paneID) {
		return a.paneID
	}
	return ""
}

// sayProvider is the tmux chat's provider name as the operator knows it
// (e.g. "agy", "claude", "codex"), or "the Marshal chat" when unknown.
func (w *Workspace) sayProvider() string {
	w.tmuxMu.Lock()
	var p string
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil {
		p = a.provider
	}
	w.tmuxMu.Unlock()
	if name := providerWorker(strings.TrimSpace(p)); name != "" {
		return name
	}
	return "the Marshal chat"
}

// terminalChatPrompt describes the dialog on the live planner pane.
func (w *Workspace) terminalChatPrompt() string {
	text, _ := w.terminalChatPromptKind()
	return text
}

// terminalChatPromptKind is terminalChatPrompt plus whether the dialog is the
// CLI's own setup prompt (folder trust, hooks). Both come from one lock.
func (w *Workspace) terminalChatPromptKind() (string, bool) {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	a := w.tmuxActiveWins["marshal-chat"]
	if a == nil || a.chatPrompt == chatWaitNone || a.state == "failed" || a.state == "restarting" {
		return "", false
	}
	setup := a.chatPrompt == chatWaitTrust || a.chatPrompt == chatWaitHooks
	name := "The planner"
	switch canonicalNeutralProvider(a.provider) {
	case "claude":
		name = "Claude"
	case "codex":
		name = "Codex"
	case "agy", "antigravity":
		name = "Antigravity"
	case "opencode":
		name = "OpenCode"
	}
	if line := providerDialogWords(name, a.chatPrompt); line != "" {
		return line, false
	}
	switch a.chatPrompt {
	case chatWaitTrust:
		return chatTrustWords(name), setup
	case chatWaitHooks:
		return name + " asks you to review hooks. In terminal chat (F11 from the Board), read the choices and decide there.", setup
	case chatWaitPermission:
		return name + " asks permission to continue. In terminal chat (F11 from the Board), read the choices and decide there.", setup
	default:
		return name + " is asking a question in the terminal chat. Press F11 from the terminal Board and use the keys shown to answer.", setup
	}
}

// sayWait pauses one poll interval before looking at the chat again; it
// releases any queued messages and returns false if ctx ends first.
func (w *Workspace) sayWait(ctx context.Context) bool {
	t := time.NewTimer(sayPoll)
	select {
	case <-ctx.Done():
		t.Stop()
		w.dropSaid()
		return false
	case <-t.C:
		return true
	}
}

// deliverSaid types the queued messages into the tmux chat, oldest first,
// each only once the chat is idle at an empty prompt. After typing one it
// keeps looking at the chat until that turn ends, retaining uncertain turns
// without replay; while the chat waits on the owner
// it says so instead of "busy".
func (w *Workspace) deliverSaid(ctx context.Context) {
	told := map[int]bool{}
	var watch *sayWatch
	var shown chatWait     // what the Board last said the chat waits for
	var shownWords string  // the waiting line the Board last showed
	var shownReview string // the review command the Board last described
	var errTold string     // the network error the Board last showed
	var pausedFrame string // frame where a twice-failed network error paused queued messages
	// held is the last time the chat waited on the owner or lost a turn to
	// the network. Neither is the Marshal staying busy, so the give-up clock
	// of a queued message starts again from it: a queued message is kept
	// for as long as the owner or the network holds the chat up.
	var held time.Time
	// trustPending is set when the chat showed a trust prompt; lastBusy is
	// the last look at which the chat was not idle at its prompt.
	var trustPending bool
	var lastBusy time.Time
	for {
		w.say.mu.Lock()
		queued := len(w.say.pending) > 0
		if !queued && watch == nil && shown == chatWaitNone {
			w.say.running = false
			w.say.mu.Unlock()
			return
		}
		var item sayItem
		if queued {
			item = w.say.pending[0]
		}
		w.say.mu.Unlock()
		pop := func() {
			w.say.mu.Lock()
			if len(w.say.pending) > 0 && w.say.pending[0].id == item.id {
				w.say.pending = w.say.pending[1:]
			}
			w.say.mu.Unlock()
		}
		if item.delivery != nil && item.delivery.Err() != nil {
			pop()
			continue
		}
		pane := w.sayPane()
		frame, idle := "", false
		if pane != "" {
			w.submitOwnLeftover(ctx, pane, queued)
			frame, idle = w.chatIdleFrame(ctx, pane)
		} else {
			// No chat, no turn to watch.
			if watch != nil {
				w.endMarshalMergeTurn(watch.item.messageID)
			}
			watch = nil
			pausedFrame = ""
		}
		if watch != nil && !idle {
			watch.started = true
		}
		if !idle {
			lastBusy = time.Now()
		}
		if pausedFrame != "" {
			if frame != "" && frame != pausedFrame && (!idle || chatNetworkError(frame, "", "") == "") {
				pausedFrame = ""
			} else {
				held = time.Now()
			}
		}

		// A question only the owner can answer: say what waits for whom,
		// once, and mark the queued message as waiting on them.
		wait := chatWaitNone
		if !idle {
			surface, _ := chatComposerSurface(w.chatComposerDialect(), frame)
			wait = chatWaitingFor(surface)
			if providerDialogOpen(surface) {
				wait = chatWaitTrust
			}
		}
		// The Marshal's own draft review is said in plain words; the raw
		// command line is kept in Activity for an owner who wants to check it.
		var review chatReviewAsk
		if wait == chatWaitPermission {
			review, _ = chatReviewAskIn(frame)
		}
		if wait != chatWaitNone || pane != "" && w.chatStartupBlocksDelivery(pane) {
			held = time.Now()
		}
		if wait == chatWaitTrust {
			trustPending = true
		}
		if wait != shown || review.argv != shownReview {
			if wait == chatWaitNone && shownWords != "" {
				// The prompt is gone from the chat: the waiting line goes
				// with it, unless something newer replaced it already.
				w.clearAnswerIf(shownWords)
			}
			shown, shownReview = wait, review.argv
			shownWords = ""
			if wait != chatWaitNone {
				if review.argv != "" {
					w.addNote(review.plain+". The command the Marshal chat asks to run: "+review.argv, false)
				}
				shownWords = chatWaitWords(w.sayProvider(), wait, queued, item.runtime, review)
				w.memoryAnswer(shownWords, false)
			}
			if queued {
				told[item.id] = true
				why := ""
				if wait != chatWaitNone {
					why = "waiting for you in the chat"
				}
				w.sayNote(sayEcho{id: item.id, At: item.at, Text: item.text, State: sayQueued, Why: why, Runtime: item.runtime})
			}
		}

		// A network error cannot prove whether the provider accepted a turn.
		// Retain its intent and pause the queue without replaying it.
		if wait == chatWaitNone && pane != "" && pausedFrame == "" && (watch != nil || queued) {
			sent, before := "", ""
			if watch != nil {
				sent, before = watch.item.text, watch.before
			}
			if line := chatNetworkError(frame, before, sent); line != "" {
				held = time.Now()
				who := w.sayProvider()
				switch {
				case watch != nil:
					w.endMarshalMergeTurn(watch.item.messageID)
					watch = nil
					errTold = line
					msg := "Network error in the Marshal chat: " + who + " said “" + line + "”. Delivery is uncertain; no message was resent. Open the chat (F11) and check provider history. /view chat pending shows saved owner text."
					if queued {
						pausedFrame = frame
						told[item.id] = true
						w.sayNote(sayEcho{id: item.id, At: item.at, Text: item.text, State: sayQueued, Why: "paused after network error", Runtime: item.runtime})
						msg += " Queued messages stay queued."
					}
					w.memoryAnswer(msg, true)
				case errTold != line:
					// A turn Marshal did not type (the briefing, or the
					// owner in the chat): nothing to send again.
					errTold = line
					if idle {
						w.memoryAnswer("Network error in the Marshal chat: "+who+" said “"+line+"”. "+sayWhose(item.runtime, "Sending your queued message now.", "Sending Marshal's queued notice now."), true)
					} else {
						told[item.id] = true
						w.sayNote(sayEcho{id: item.id, At: item.at, Text: item.text, State: sayQueued, Why: "chat hit a network error", Runtime: item.runtime})
						w.memoryAnswer("Network error in the Marshal chat: "+who+" said “"+line+"”. "+sayWhose(item.runtime, "Your queued message stays queued for its next prompt.", "Marshal's notice stays queued for its next prompt."), true)
					}
				}
			} else if watch != nil && (idle && (watch.started || time.Since(watch.at) > sayTurnSettle) || time.Since(watch.at) > sayGiveUp) {
				w.endMarshalMergeTurn(watch.item.messageID)
				// Correlate this observed turn to the paste's local message ID.
				// A timeout alone does not prove completion; retain the intent.
				if idle && (watch.started || time.Since(watch.at) > sayTurnSettle) {
					if err := completePasteIntent(watch.item); err != nil {
						w.RecordActivity("Chat outbox: " + err.Error())
					}
					w.architectureRequests.turnEnded(watch.item.messageID)
				}
				watch = nil
				errTold = ""
			}
		}

		if !queued {
			if !w.sayWait(ctx) {
				return
			}
			continue
		}
		err := errChatBusy
		var before string
		// An input box seen right after a trust prompt is not ready yet: the
		// CLI still submits its own opening turn. Wait until it has held
		// still for sayTrustSettle.
		if trustPending && idle && time.Since(lastBusy) >= sayTrustSettle {
			trustPending = false
		}
		if idle && watch == nil && pausedFrame == "" && !trustPending {
			if item.delivery != nil && item.delivery.Err() != nil {
				pop()
				continue
			}
			revert := w.noteMarshalTurn(item.messageID, !item.runtime, item.text)
			before, err = w.typeIntoChat(ctx, pane, item.text)
			if err != nil {
				revert()
			}
		}
		giveUpFrom := item.at
		if held.After(giveUpFrom) {
			giveUpFrom = held
		}
		switch {
		case err == nil:
			pop()
			w.sayNote(sayEcho{id: item.id, At: item.at, Text: item.text, State: saySent, Runtime: item.runtime})
			watch = &sayWatch{item: item, before: before, at: time.Now()}
			errTold = ""
			continue
		case ctx.Err() != nil:
			w.dropSaid()
			return
		case !errors.Is(err, errChatBusy):
			pop()
			w.sayNote(sayEcho{id: item.id, At: item.at, Text: item.text, State: sayFailed, Why: err.Error(), Runtime: item.runtime})
			w.memoryAnswer(sayWhose(item.runtime, "Your message did not reach the Marshal chat: ", "Marshal's notice did not reach the Marshal chat: ")+err.Error(), true)
			continue
		case time.Since(giveUpFrom) > sayGiveUp:
			pop()
			w.sayNote(sayEcho{id: item.id, At: item.at, Text: item.text, State: sayFailed, Why: "the chat stayed busy", Runtime: item.runtime})
			w.memoryAnswer(sayWhose(item.runtime, "The Marshal chat stayed busy, so your message was not sent. Press F11 to open the chat and type it there.", "The Marshal chat stayed busy, so Marshal's notice was not sent."), true)
			continue
		case !told[item.id]:
			told[item.id] = true
			why := ""
			if wait != chatWaitNone {
				why = "waiting for you in the chat"
			} else if pausedFrame != "" {
				why = "paused after network error"
			}
			w.sayNote(sayEcho{id: item.id, At: item.at, Text: item.text, State: sayQueued, Why: why, Runtime: item.runtime})
			if wait != chatWaitNone {
				shownWords = chatWaitWords(w.sayProvider(), wait, true, item.runtime, review)
				w.memoryAnswer(shownWords, false)
			} else if pausedFrame == "" && !item.runtime {
				w.memoryAnswer("Marshal chat busy: your message is queued for its next prompt.", false)
			}
		}
		if !w.sayWait(ctx) {
			return
		}
	}
}

// dropSaid ends a deliverer that was stopped: the queue is released, so a
// later message starts a new deliverer, and each waiting message shows as
// not sent in plain words instead of "sending" forever.
func (w *Workspace) dropSaid() {
	w.say.mu.Lock()
	left := w.say.pending
	w.say.pending = nil
	w.say.running = false
	w.say.mu.Unlock()
	for _, item := range left {
		w.sayNote(sayEcho{id: item.id, At: item.at, Text: item.text, State: sayFailed, Why: "MARSHAL stopped before it was sent", Runtime: item.runtime})
	}
}

// sayWhose picks the owner's or the runtime's wording for a message.
func sayWhose(runtime bool, owner, notice string) string {
	if runtime {
		return notice
	}
	return owner
}

// errChatBusy is a chat that is not idle at an empty prompt yet.
var errChatBusy = errors.New("the Marshal chat is busy")

// typeIntoChat pastes text into the chat's prompt and submits it, only when
// the chat is idle at an empty prompt; otherwise it returns errChatBusy and
// types nothing. On success it returns the plain frame captured just before
// pasting so the deliverer can tell new turn output from older lines.
func (w *Workspace) typeIntoChat(ctx context.Context, pane, text string) (string, error) {
	before, err := w.typeIntoChatStrict(ctx, pane, text)
	if errors.Is(err, errChatUnsubmitted) {
		// The paste is recorded as ours and the Board keeps pressing Enter
		// for it; the owner is told it is waiting, never left to wonder.
		const status = "Marshal pasted a message into the Marshal chat but Enter has not taken it yet. Marshal keeps trying; if it stays, open the chat (F11) and press Enter."
		w.noteUnsentPaste(pane, text, status, nil)
		w.memoryAnswer(status, true)
		return before, nil
	}
	return before, err
}

// typeIntoChatStrict is typeIntoChat, but a paste left unsent comes back as
// errChatUnsubmitted (the paste stays recorded as ours) instead of success.
// A message whose paste of ours is still in the input is submitted, not
// pasted again.
func (w *Workspace) typeIntoChatStrict(ctx context.Context, pane, text string) (string, error) {
	w.chatTypeMu.Lock()
	defer w.chatTypeMu.Unlock()
	if w.chatStartupBlocksDelivery(pane) {
		return "", errChatBusy
	}
	run := w.runChat()
	d := w.chatComposerDialect()
	if own, ok := ownPasteFor(pane); ok && own.text == text {
		if styled, err := run(ctx, "capture-pane", "-p", "-e", "-t", pane); err == nil && !promptOnlyDim(string(styled)) {
			// A dimmed suggestion of the same words is not our paste.
			frame := StripANSI(string(styled))
			if _, left := ownLeftover(d, pane, frame); left {
				if chatBusyNearPrompt(frame) {
					return "", errChatBusy
				}
				if err := submitChatTurnAs(ctx, run, d, pane, text, deliverEnterTries, deliverEnterWait, false); err != nil {
					return "", err
				}
				w.settleUnsentPaste(pane, true, false)
				return frame, nil
			}
		}
	}
	before, ok := w.chatIdleFrame(ctx, pane)
	if !ok {
		return "", errChatBusy
	}
	// A provider dialog (trust this folder, allow this step) can be drawn
	// between the idle look above and the paste: keys typed into it would
	// move its selection. Look again right before pasting and hold the
	// text while any such dialog is up.
	if last, err := run(ctx, "capture-pane", "-p", "-e", "-t", pane); err != nil {
		return "", err
	} else {
		surface, _ := chatComposerSurface(d, string(last))
		if providerDialogOpen(surface) || chatWaitingFor(surface) != chatWaitNone {
			return "", errChatBusy
		}
	}
	buffer := "marshal-say"
	if _, err := run(ctx, "set-buffer", "-b", buffer, "--", text); err != nil {
		return "", err
	}
	if _, err := run(ctx, "paste-buffer", "-d", "-p", "-b", buffer, "-t", pane); err != nil {
		_, _ = run(context.WithoutCancel(ctx), "delete-buffer", "-b", buffer)
		return "", err
	}
	// From here the text is in the input: record it as ours before anything
	// can fail, so an error leaves a paste the Board still submits.
	rememberOwnPaste(pane, text, "")
	markPanePaste(ctx, run, pane, "")
	// The paste must have landed in the prompt before Enter submits it.
	deadline := time.Now().Add(2 * time.Second)
	for {
		frame, err := run(ctx, "capture-pane", "-p", "-t", pane)
		if err != nil {
			return "", err
		}
		if string(frame) != before {
			break
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("%w: the chat did not show the pasted message", errChatUnsubmitted)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	// A paste the provider holds unsent ("[Pasted text #1]") is ours and
	// stays recorded as ours: the next look submits it (submitOwnLeftover).
	if err := submitChatTurnAs(ctx, run, d, pane, text, deliverEnterTries, deliverEnterWait, true); err != nil {
		if ctx.Err() == nil && !errors.Is(err, errChatUnsubmitted) {
			// Our paste is in the input and recorded; whatever kept it from
			// being verified, it waits unsent rather than failed.
			err = fmt.Errorf("%w: %v", errChatUnsubmitted, err)
		}
		return "", err
	}
	return before, nil
}

// runChat is the tmux command runner the chat delivery uses.
func (w *Workspace) runChat() chatRunner {
	if w.chatRun != nil {
		return w.chatRun
	}
	return func(ctx context.Context, args ...string) ([]byte, error) {
		return tmux.RunCommand(ctx, args...)
	}
}

// chatComposerDialect is the input-box dialect of the tmux chat's provider.
func (w *Workspace) chatComposerDialect() composerDialect {
	w.tmuxMu.Lock()
	provider := ""
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil {
		provider = a.provider
	}
	w.tmuxMu.Unlock()
	return composerDialectFor(provider)
}

// submitOwnLeftover presses Enter for a paste of ours the provider still
// holds unsent, so it neither waits for the owner nor reads as their draft.
// open says the Board holds a message for the chat it has not delivered yet:
// then a bare placeholder no record names (an earlier Board process pasted
// it before a restart or rebind) is ours too.
func (w *Workspace) submitOwnLeftover(ctx context.Context, pane string, open bool) {
	// mark is the Board's own note on the pane that a paste of its own is
	// there unsent; it outlives this process, so the placeholder a Board
	// left before it restarted is still known as the Board's.
	mark, marked := "", false
	if _, ok := ownPasteFor(pane); !ok && !open {
		if mark, marked = panePasteMark(ctx, w.runChat(), pane); !marked {
			return
		}
	}
	w.chatTypeMu.Lock()
	defer w.chatTypeMu.Unlock()
	if w.chatStartupBlocksDelivery(pane) {
		return
	}
	styled, err := w.runChat()(ctx, "capture-pane", "-p", "-e", "-t", pane)
	if err != nil {
		return
	}
	// The input is read off the styled frame: a dimmed provider suggestion
	// is not our paste even when its words equal ours (Claude often suggests
	// the very answer the Board sent), and Enter on it would send it.
	frame := StripANSI(string(styled))
	suggestion := promptOnlyDim(string(styled))
	d := w.chatComposerDialect()
	own, ok := ownPaste{}, false
	if !suggestion {
		own, ok = ownLeftover(d, pane, frame)
		if !ok && open {
			own, ok = adoptOrphanPaste(d, pane, frame)
		}
		if !ok && marked {
			own, ok = adoptMarkedPaste(d, pane, frame, mark)
		}
	}
	if !ok {
		if suggestion || composerClear(d, frame) {
			if p, had := ownPasteFor(pane); had {
				w.settleUnsentPaste(pane, pasteLeftInput(frame, p.text), true)
			}
			forgetOwnPaste(pane)
			if marked {
				clearPanePaste(ctx, w.runChat(), pane)
			}
		}
		return
	}
	if !chatBusyNearPrompt(frame) {
		// Whose text the leftover was is not known here: it never counts
		// as the owner's order.
		revert := w.noteMarshalTurn("leftover:"+pane, false)
		if err := submitChatTurnAs(ctx, w.runChat(), d, pane, own.text, deliverEnterTries, deliverEnterWait, false); err != nil {
			revert()
		} else {
			w.settleUnsentPaste(pane, true, true)
		}
	}
}

// chatIdleFrame reports whether the chat pane sits idle at an empty prompt,
// with the plain frame it judged: not in copy mode, not dead, the frame
// unchanged across saySettle, and chatPromptIdle on it. When not idle it
// still returns the plain text of the frame it already captured so the
// deliverer can tell a provider prompt or network error from busy work
// without an extra capture-pane call.
func (w *Workspace) chatIdleFrame(ctx context.Context, pane string) (string, bool) {
	if w.chatStartupBlocksDelivery(pane) {
		frame, _ := w.runChat()(ctx, "capture-pane", "-p", "-e", "-t", pane)
		return string(frame), false
	}
	status, err := w.runChat()(ctx, "display-message", "-p", "-t", pane, "#{pane_id} #{pane_in_mode} #{pane_dead}")
	if err != nil || strings.TrimSpace(string(status)) != pane+" 0 0" {
		return "", false
	}
	first, err := w.runChat()(ctx, "capture-pane", "-p", "-e", "-t", pane)
	if err != nil {
		return "", false
	}
	select {
	case <-ctx.Done():
		return "", false
	case <-time.After(saySettle):
	}
	second, err := w.runChat()(ctx, "capture-pane", "-p", "-e", "-t", pane)
	if err != nil {
		return "", false
	}
	clear := composerClear(w.chatComposerDialect(), string(second))
	noteChatInput(pane, clear)
	if string(first) != string(second) || !clear {
		return string(second), false
	}
	plain, err := w.runChat()(ctx, "capture-pane", "-p", "-t", pane)
	if err != nil {
		return StripANSI(string(second)), false
	}
	return string(plain), true
}

// chatWait names a provider prompt in the tmux chat that only the owner can
// answer (Marshal never clicks through provider trust or permission prompts).
type chatWait int

const (
	chatWaitNone chatWait = iota
	chatWaitTrust
	chatWaitPermission
	chatWaitQuestion
	// chatWaitHooks is Codex's own "Hooks need review" question. Only the
	// owner answers it; Marshal never does.
	chatWaitHooks
	chatWaitRate
	chatWaitModel
	chatWaitSignIn
)

const answerInChat = " in the chat — F11 to answer"

func providerDialogWords(name string, wait chatWait) string {
	switch wait {
	case chatWaitRate:
		return name + " asks about its rate limit" + answerInChat
	case chatWaitModel:
		return name + " asks about switching models" + answerInChat
	case chatWaitSignIn:
		return name + " asks for sign-in" + answerInChat
	}
	return ""
}

// chatWaitWords puts a provider prompt in plain words: who is waiting for
// whom, and the key that takes the owner straight to it. review, when its
// plain words are set, is the Marshal's own draft review the permission
// prompt is for.
func chatWaitWords(who string, wait chatWait, queued, runtime bool, review chatReviewAsk) string {
	var msg string
	switch {
	case wait == chatWaitRate || wait == chatWaitModel || wait == chatWaitSignIn:
		msg = providerDialogWords(who, wait)
	case wait == chatWaitTrust:
		msg = chatTrustWords(who)
	case wait == chatWaitPermission && review.plain != "":
		msg = "Waiting for you: " + review.plain + " — open the chat (F11) and choose Yes or No. Activity has the exact command."
	case wait == chatWaitPermission:
		msg = "Waiting for you: " + who + " asks permission to continue — open the chat (F11) and choose Yes or No."
	case wait == chatWaitHooks:
		msg = "Waiting for you: " + who + " asks you to review hooks (its own question). Marshal does not need those hooks — open the chat (F11) and decide there."
	case wait == chatWaitQuestion:
		msg = "Waiting for you: " + who + " is asking a question in the terminal chat. Answer it there."
	default:
		return ""
	}
	if queued {
		msg += sayWhose(runtime, " Your message stays queued until you answer.", " Marshal's notice stays queued until you answer.")
	}
	return msg
}

// chatReviewAsk is a permission prompt in the Marshal chat for the
// Marshal's own fresh-context review of its draft: the protocol's built-in
// design review starts another provider's CLI (for example
// "codex exec --ephemeral --skip-git-repo-check -s read-only …"). The Board
// says it in plain words; the command itself, as the chat shows it, goes to
// Activity, where a click shows all of it.
type chatReviewAsk struct {
	plain string // "The Marshal asks Codex to review its design draft (read-only)"
	argv  string // the command as the chat's prompt shows it, redacted
}

// reviewCLIs are the provider CLIs' one-shot forms the Marshal starts a
// reviewer with, and the reviewer's name in plain words.
var reviewCLIs = []struct {
	re   *regexp.Regexp
	name string
}{
	{regexp.MustCompile(`\bcodex\s+exec\b`), "Codex"},
	{regexp.MustCompile(`\bclaude\s+(-p|--print)\b`), "Claude"},
	{regexp.MustCompile(`\bgemini\s+(-p|--prompt)\b`), "Gemini"},
	{regexp.MustCompile(`\bopencode\s+run\b`), "OpenCode"},
}

// reviewReadOnly and reviewWritable decide "(read-only)". Only a sandbox the
// command itself asks for counts, and any flag that widens it wins: the plain
// words must never call a command read-only that is not.
var (
	reviewReadOnly = regexp.MustCompile(`(-s|--sandbox)[\s=]+read-only\b|--permission-mode[\s=]+plan\b`)
	reviewWritable = regexp.MustCompile(`danger-full-access|workspace-write|--full-auto|--yolo|--dangerously|bypass|--permission-mode[\s=]+(acceptEdits|bypassPermissions)`)
)

// chatReviewAskIn finds, in a chat frame waiting on a permission prompt, a
// provider CLI started to review the Marshal's draft and describes it. The
// command may wrap over a few lines in a narrow pane; it ends at the
// prompt's question or its choices. ok is false for any other command, which
// keeps the generic "asks permission to continue" words.
func chatReviewAskIn(frame string) (chatReviewAsk, bool) {
	lines := plainPaneLines(frame)
	tail := lines[max(0, len(lines)-20):]
	for i, line := range tail {
		for _, cli := range reviewCLIs {
			loc := cli.re.FindStringIndex(line)
			if loc == nil {
				continue
			}
			parts := []string{line[loc[0]:]}
			for _, more := range tail[i+1 : min(len(tail), i+6)] {
				if reviewPromptChrome(more) {
					break
				}
				parts = append(parts, more)
			}
			argv := strings.Join(parts, " ")
			what := "its draft"
			low := strings.ToLower(argv)
			switch {
			case strings.Contains(low, "concepts_brief") || strings.Contains(low, "concepts brief"):
				what = "its concepts brief"
			case strings.Contains(low, "design"):
				what = "its design draft"
			}
			plain := "The Marshal asks " + cli.name + " to review " + what
			if reviewReadOnly.MatchString(argv) && !reviewWritable.MatchString(argv) {
				plain += " (read-only)"
			}
			return chatReviewAsk{plain: plain, argv: chattransport.OneLine(cleanBoard(RedactContent(argv, nil)), 2000)}, true
		}
	}
	return chatReviewAsk{}, false
}

// reviewPromptChrome is a line of the permission prompt around a command:
// the question, a numbered or arrowed choice, or a confirm hint.
func reviewPromptChrome(line string) bool {
	low := strings.ToLower(strings.TrimSpace(line))
	if strings.HasSuffix(low, "?") || linesContainAny([]string{low}, chatPermissionPhrases) {
		return true
	}
	for _, p := range []string{"❯", "›", "> ", "1.", "2.", "3.", "yes", "no,", "no ", "esc "} {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

var (
	chatTrustPhrases = []string{
		"do you trust the contents of",
		"do you trust the files in",
		"trust this folder",
		"trust this project",
		"trust this directory",
		"trust this workspace",
		"trust the files in this folder",
		"is this a project you created or one you trust",
		"do you trust the authors of the files in this folder",
		"trust the files in this workspace",
	}
	chatPermissionPhrases = []string{
		"allow once",
		"allow always",
		"allow for this session",
		"would you like to run the following command",
		"press enter to confirm or esc to cancel",
		"enter to submit | esc to cancel",
		"enter to confirm",
		"waiting for approval",
		"waiting for your approval",
		"needs your approval",
	}
	chatNetworkPhrases = []string{
		"there was a network issue",
		"network issue connecting",
		"network error",
		"apiconnectionerror",
		"connection error",
		"connection reset",
		"connection refused",
		"connection timed out",
		"connection lost",
		"lost connection",
		"failed to connect",
		"unable to connect",
		"could not connect",
		"cannot connect to",
		"error connecting to",
		"stream disconnected",
		"stream closed unexpectedly",
		"socket hang up",
		"fetch failed",
		"request timed out",
		"upstream connect error",
		"econnreset",
		"econnrefused",
		"etimedout",
		"enotfound",
	}
)

// providerDialogOpen reports whether the chat shows a trust question with
// a visible choice or footer for answering it. It is deliberately
// narrower than chatWaitingFor, which reads the same frame only to say what
// the chat waits for: an idle chat whose scrollback merely mentions a dialog
// still takes messages.
func providerDialogOpen(frame string) bool {
	lines := plainPaneLines(frame)
	tail := lines[max(0, len(lines)-20):]
	if !linesContainAny(tail, chatTrustPhrases) {
		return false
	}
	for i := len(tail) - 1; i >= 0; i-- {
		line := tail[i]
		low := strings.ToLower(line)
		if strings.HasSuffix(low, "[y/n]") || strings.HasSuffix(low, "(y/n)") ||
			strings.Contains(low, "enter to confirm") || strings.Contains(low, "enter submit") ||
			strings.Contains(low, "enter to continue") {
			return true
		}
		for _, m := range []string{"❯", "›", ">"} {
			if after, ok := strings.CutPrefix(line, m); ok {
				low := strings.ToLower(strings.TrimSpace(after))
				if low == "" {
					// A fresh composer below the old question has no menu
					// selection. Ignore the menu left above it.
					return false
				}
				if menuChoice.MatchString(low) {
					low = strings.TrimSpace(low[strings.IndexAny(low, ".)")+1:])
				}
				if strings.HasPrefix(low, "yes") || strings.HasPrefix(low, "no") {
					return true
				}
			}
		}
	}
	return false
}

// chatWaitingFor inspects a captured chat frame and reports whether the
// provider CLI is sitting on a trust or permission prompt waiting for the
// owner. Trust is checked before permission because trust dialogs often also
// carry "Enter to confirm".
func chatWaitingFor(frame string) chatWait {
	lines := plainPaneLines(frame)
	if len(lines) == 0 || chatActiveWork(lines) {
		return chatWaitNone
	}
	tail := lines[max(0, len(lines)-20):]
	// Look for a provider choice, not ordinary quota status or a
	// conversational mention of a model. The caller has already removed
	// history above a fresh composer.
	low := strings.ToLower(strings.Join(strings.Fields(strings.Join(tail, " ")), " "))
	choice := strings.Contains(low, "1/2") || strings.Contains(low, "1. ") ||
		strings.Contains(low, "enter to ") || strings.Contains(low, "esc to cancel")
	switching := strings.Contains(low, "switch to ") && (choice || strings.Contains(low, "?"))
	switch {
	case strings.Contains(low, "approaching rate limit") && (choice || switching),
		strings.Contains(low, "rate limit") && switching:
		return chatWaitRate
	case switching && (choice || strings.Contains(low, "switch to gpt-")):
		return chatWaitModel
	case choice && (strings.Contains(low, "sign in") || strings.Contains(low, "log in") || strings.Contains(low, "sign-in")):
		return chatWaitSignIn
	}
	if linesContainAny(tail, []string{"hooks need review"}) {
		return chatWaitHooks
	}
	if linesContainAny(tail, chatTrustPhrases) {
		return chatWaitTrust
	}
	if linesContainAny(tail, chatPermissionPhrases) {
		return chatWaitPermission
	}
	for _, line := range tail {
		low := strings.ToLower(strings.Join(strings.Fields(line), " "))
		// OpenCode's native question footer renders separately from its
		// composer. The combination distinguishes it from a chat reply.
		if strings.Contains(low, "esc dismiss") &&
			linesContainAny([]string{low}, []string{"enter submit", "enter toggle", "enter confirm"}) {
			return chatWaitQuestion
		}
		// Claude's "Do you want to proceed?" and similar prompts start the
		// line; a conversational question like "How do you want to proceed?"
		// does not.
		if strings.HasPrefix(low, "do you want to ") ||
			strings.HasPrefix(low, "allow the ") && strings.Contains(low, "mcp server to run tool") ||
			strings.HasPrefix(low, "allow ") && strings.HasSuffix(low, "?") ||
			strings.HasSuffix(low, "[y/n]") ||
			strings.HasSuffix(low, "(y/n)") {
			return chatWaitPermission
		}
	}
	return chatWaitNone
}

// chatNetworkError reports a provider network error that ended the latest
// turn in frame, or "" if none is present. When sent is non-empty it looks
// only after the last echoed occurrence of sent (or compares against before
// when sent was collapsed by paste), so an earlier error still visible above
// a retry never falsely fails the retry.
func chatNetworkError(frame, before, sent string) string {
	lines := plainPaneLines(frame)
	if len(lines) == 0 || chatActiveWork(lines) {
		return ""
	}
	if before != "" && strings.TrimSpace(StripANSI(frame)) == strings.TrimSpace(StripANSI(before)) {
		return ""
	}
	if sent != "" {
		if idx := findSentLine(lines, sent); idx >= 0 {
			return networkErrorFromTail(lines[idx+1:])
		}
		// Sent text was not echoed verbatim (e.g. collapsed paste marker):
		// only report when frame has more network error lines than before.
		beforeLines := plainPaneLines(before)
		if countNetworkErrors(lines) <= countNetworkErrors(beforeLines) {
			return ""
		}
	}
	return networkErrorFromTail(lines)
}

func networkErrorFromTail(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	lastPrompt := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if isPromptLine(lines[i]) {
			lastPrompt = i
			break
		}
	}
	// First check lines after the last prompt (e.g. error printed before the
	// next prompt appears).
	if lastPrompt >= 0 && lastPrompt+1 < len(lines) {
		if match := scanNetworkErrorWindow(lines[lastPrompt+1:]); match != "" {
			return match
		}
	}
	// If the last prompt sits at the bottom (with at most two footer/status
	// lines below it), check the end of the turn immediately above that
	// prompt, stopping at any earlier prompt line so an old turn's error
	// never leaks past a newer turn.
	end := len(lines)
	if lastPrompt >= 0 && len(lines)-1-lastPrompt <= 2 {
		end = lastPrompt
	}
	start := max(0, end-3)
	for i := end - 1; i >= start; i-- {
		if isPromptLine(lines[i]) {
			start = i + 1
			break
		}
	}
	return scanNetworkErrorWindow(lines[start:end])
}

func scanNetworkErrorWindow(window []string) string {
	for i := len(window) - 1; i >= 0; i-- {
		if isPromptLine(window[i]) {
			continue
		}
		if isNetworkErrorLine(window[i]) {
			return chattransport.OneLine(cleanBoard(window[i]), 140)
		}
		// A narrow docked pane can wrap one error sentence across two lines;
		// join with the line above when the lower line is a continuation or
		// the upper line alone did not already complete a match.
		if i > 0 && !isPromptLine(window[i-1]) && (!isNetworkErrorLine(window[i-1]) || startsLower(window[i])) {
			joined := window[i-1] + " " + window[i]
			if isNetworkErrorLine(joined) {
				return chattransport.OneLine(cleanBoard(joined), 140)
			}
		}
	}
	return ""
}

func isNetworkErrorLine(line string) bool {
	low := strings.ToLower(line)
	for _, p := range chatNetworkPhrases {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

func countNetworkErrors(lines []string) int {
	n := 0
	for i := 0; i < len(lines); i++ {
		if isPromptLine(lines[i]) {
			continue
		}
		if isNetworkErrorLine(lines[i]) {
			n++
			continue
		}
		if i+1 < len(lines) && !isPromptLine(lines[i+1]) && !isNetworkErrorLine(lines[i+1]) && isNetworkErrorLine(lines[i]+" "+lines[i+1]) {
			n++
			i++
		}
	}
	return n
}

func linesContainAny(lines, phrases []string) bool {
	for i, line := range lines {
		low := strings.ToLower(line)
		for _, p := range phrases {
			if strings.Contains(low, p) {
				return true
			}
		}
		if i+1 < len(lines) {
			joined := low + " " + strings.ToLower(lines[i+1])
			for _, p := range phrases {
				if strings.Contains(joined, p) {
					return true
				}
			}
		}
	}
	return false
}

// chatActiveWork reports whether the bottom of the pane shows a running-turn
// interrupt hint: a provider that is actively working is neither sitting on
// a modal prompt nor finished with a network error.
func chatActiveWork(lines []string) bool {
	for _, line := range lines[max(0, len(lines)-6):] {
		low := strings.ToLower(line)
		if strings.Contains(low, "esc to interrupt") || strings.Contains(low, "ctrl+c to interrupt") {
			return true
		}
	}
	return false
}

// plainPaneLines strips ANSI escapes and box borders from frame and returns
// its non-empty text lines.
func plainPaneLines(frame string) []string {
	var out []string
	for _, raw := range strings.Split(StripANSI(frame), "\n") {
		line := strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), "│┃║|"))
		if line != "" && !isBoxRule(line) {
			out = append(out, line)
		}
	}
	return out
}

func isBoxRule(line string) bool {
	for _, r := range line {
		if !strings.ContainsRune("─━═╭╮╰╯┌┐└┘├┤┬┴┼+- ", r) {
			return false
		}
	}
	return true
}

func isPromptLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	for _, m := range promptMarkers {
		if trimmed == m || strings.HasPrefix(trimmed, m+" ") || strings.HasPrefix(trimmed, m+"\u00a0") {
			return true
		}
	}
	return false
}

func startsLower(s string) bool {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(s))
	return unicode.IsLower(r)
}

// findSentLine returns the index of the last line in lines that echoes the
// opening of sent, so only output after the latest send is inspected.
func findSentLine(lines []string, sent string) int {
	needle := ""
	for _, l := range strings.Split(sent, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			needle = l
			break
		}
	}
	if needle == "" {
		return -1
	}
	// Cap the needle so a long message wrapped by a narrow pane still matches
	// on its first line.
	if runes := []rune(needle); len(runes) > 40 {
		needle = string(runes[:40])
	}
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if len(needle) >= 6 {
			if strings.Contains(line, needle) {
				return i
			}
			continue
		}
		// Short messages (e.g. "hi", "in") only match as the prompt's own
		// body, never as a substring inside a provider error word like "again".
		body := strings.TrimSpace(stripPromptPrefix(line))
		if body == needle || strings.HasPrefix(body, needle+" ") {
			return i
		}
	}
	return -1
}

func stripPromptPrefix(line string) string {
	for _, p := range []string{"got:", ">", "›", "❯"} {
		if after, ok := strings.CutPrefix(line, p); ok {
			return after
		}
	}
	return line
}

// chatBusyWords are what provider CLIs show near their prompt while a turn
// runs or a dialog waits for a choice.
var chatBusyWords = []string{
	"esc to interrupt", "esc to cancel", "ctrl+c to interrupt",
	"enter to submit", "enter to confirm", "do you want to",
	"do you trust the contents of", "do you trust the files in", "trust this folder",
}

// promptMarkers start a provider CLI's input line: Claude Code's ">" in a
// box, Codex's "›", and the "❯" of others.
var promptMarkers = []string{">", "›", "❯"}

var menuChoice = regexp.MustCompile(`^\d+[.)]\s`)

// chatPromptIdle reads a captured frame (with SGR escapes) of a provider
// CLI. It is idle when the last input line is a bare prompt or one showing
// only its dimmed placeholder, and no busy or dialog words are on that line
// or the few above it. Anything else, a draft the operator has typed
// included, is not idle: typing then would corrupt it.
func chatPromptIdle(frame string) bool {
	raw := strings.Split(strings.TrimRight(frame, "\n"), "\n")
	at := -1
	var rest string
	for i := len(raw) - 1; i >= 0 && at < 0; i-- {
		if above, _ := clippedRule(raw[i]); above {
			// An input too tall for the pane (its prompt row scrolled
			// away) holds text: never idle, whatever prompt row an
			// earlier turn left higher up.
			return false
		}
		body := strings.TrimLeft(StripANSI(raw[i]), " │┃║|")
		for _, m := range promptMarkers {
			if after, ok := strings.CutPrefix(body, m); ok && (after == "" || after[0] == ' ' || strings.HasPrefix(after, " ")) {
				at, rest = i, raw[i]
				break
			}
		}
	}
	if at < 0 {
		return false
	}
	for i := max(0, at-4); i < len(raw); i++ {
		low := strings.ToLower(StripANSI(raw[i]))
		for _, word := range chatBusyWords {
			if strings.Contains(low, word) {
				return false
			}
		}
	}
	after := promptRest(rest)
	if menuChoice.MatchString(strings.TrimSpace(StripANSI(after))) {
		return false
	}
	return onlyDim(after)
}

// promptRest is the raw line after its prompt marker.
func promptRest(line string) string {
	plain := StripANSI(line)
	body := strings.TrimLeft(plain, " │┃║|")
	cut := len(plain) - len(body)
	for _, m := range promptMarkers {
		if strings.HasPrefix(body, m) {
			cut += len(m)
			break
		}
	}
	// Walk the raw line, keeping escapes, until cut plain bytes are passed.
	n := 0
	for i := 0; i < len(line); {
		if n >= cut {
			return line[i:]
		}
		if line[i] == 0x1b {
			j := i + 1
			if j < len(line) && line[j] == '[' {
				j++
				for j < len(line) && (line[j] < 0x40 || line[j] > 0x7e) {
					j++
				}
			}
			i = j + 1
			continue
		}
		i++
		n++
	}
	return ""
}

// onlyDim reports whether every visible character of s (after the trailing
// box border) is drawn dim or grey: a placeholder, never typed text.
func onlyDim(s string) bool {
	dim := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j < len(s) && s[j] == 'm' {
				dim = sgrDim(s[i+2:j], dim)
			}
			i = j + 1
			continue
		}
		r := s[i]
		i++
		if r == ' ' || r == '\t' {
			continue
		}
		if r >= 0x80 {
			// A multi-byte rune: box borders are not text.
			ru, size := utf8.DecodeRuneInString(s[i-1:])
			i += size - 1
			if strings.ContainsRune("│┃║", ru) || unicode.IsSpace(ru) {
				continue
			}
		} else if r == '|' {
			continue
		}
		if !dim {
			return false
		}
	}
	return true
}

// sgrDim applies one SGR parameter list to the dim state: faint (2), a
// bright-black or grey foreground counts as dim; a reset or another colour
// does not.
func sgrDim(params string, dim bool) bool {
	f := strings.Split(params, ";")
	if params == "" {
		return false
	}
	for i := 0; i < len(f); i++ {
		switch p := f[i]; {
		case p == "0" || p == "22" || p == "39":
			dim = false
		case p == "2" || p == "90":
			dim = true
		case atoiSGR(p) >= 30 && atoiSGR(p) <= 37 || atoiSGR(p) >= 91 && atoiSGR(p) <= 97:
			dim = false
		case p == "38" && i+2 < len(f) && f[i+1] == "5":
			n := atoiSGR(f[i+2])
			dim = n == 8 || n >= 232 && n <= 250
			i += 2
		case p == "38" && i+4 < len(f) && f[i+1] == "2":
			dim = greyRGB(f[i+2], f[i+3], f[i+4])
			i += 4
		}
	}
	return dim
}

// greyRGB is a truecolour foreground close to grey and not bright.
func greyRGB(r, g, b string) bool {
	x, y, z := atoiSGR(r), atoiSGR(g), atoiSGR(b)
	if x < 0 || y < 0 || z < 0 {
		return false
	}
	hi, lo := max(x, y, z), min(x, y, z)
	return hi-lo <= 24 && hi <= 170
}

// atoiSGR is one SGR parameter as a number, -1 when it is not one.
func atoiSGR(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return -1
	}
	return n
}
