package tui

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// What the operator types on the Board without a leading "/" is said to the
// Marshal: it reaches the chat as their own message, so talking to the
// Marshal never needs a change of focus. A message is handed over with a
// receipt (sendMarshalChat). While the Marshal is still answering, the owner's
// message waits in the host (chat_waiting.go) and goes when that turn ends; the
// session itself says when that is.
// The owner's text is saved before it waits. A message that may have arrived
// is never sent again by itself.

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
	// handed marks a message that the host has. It is queued until the host
	// says otherwise (settleHanded).
	handed bool
}

const (
	saySending = "sending"
	sayQueued  = "queued"
	saySent    = "sent"
	sayFailed  = "not sent"
)

// sayState is the queue of messages for the Marshal and their echoes.
type sayState struct {
	// open is set while the Board's composer takes a message: s opens it,
	// so a sentence's first letter is never read as a Board key; Enter
	// sends, Esc closes.
	open    atomic.Bool
	mu      sync.Mutex
	echo    []sayEcho // newest first, bounded by sayEchoes
	pending []sayItem // oldest first
	opening []sayItem // wait for the chat to open (board_say_open.go)
	running bool      // a deliverSaid goroutine owns pending
	next    int       // last message id

	// Protected by chat.mu so a delivery sees the boundary and transport
	// together. Only an explicit conversation choice sets this boundary.
	firstLaunch uint64
	switching   int       // attached windows waiting for the host's choice
	choosing    []sayItem // typed since then, for the conversation that opens (say_choosing.go)
}

type sayItem struct {
	launch     uint64
	messageID  string
	outboxPath string // where the owner's text is saved until the chat has it
	id         int
	turn       chattransport.Turn
	at         time.Time
	delivery   context.Context
	settled    func() bool // whether a note has nothing to say any more
}

// echo is the item as Activity shows it in state.
func (i sayItem) echo(state, why string) sayEcho {
	return sayEcho{id: i.id, turnID: i.messageID, At: i.at, Text: i.turn.Text, State: state, Why: why, Runtime: !i.turn.Owner}
}

// sayWaitsNote answers a message that has to wait for the running answer.
const sayWaitsNote = "The Marshal is still answering: your message is queued and goes next."

// sayEchoes is how many messages Activity remembers.
const sayEchoes = 4

// Seams for tests: how long a queued message waits for a chat to run again
// after its chat closed, and how often a waiting message looks whether the
// Marshal is free.
var (
	sayGiveUp = 10 * time.Minute
	sayPoll   = 200 * time.Millisecond
)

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
	w.noticeUnless(ctx, text, nil)
}

// noticeUnless is noticeToMarshal for a note that is not sent when settled says
// so, now or when the Marshal is free to read it.
func (w *Workspace) noticeUnless(ctx context.Context, text string, settled func() bool) {
	if w.manualChatFree(ctx) || w.followsHost() {
		// The host of an attached window sends its notices itself, and refuses
		// this window's.
		return
	}
	_ = w.sayNotice(ctx, text, settled)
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
	return w.ownerNoticeUnless(ctx, text, nil)
}

func (w *Workspace) ownerNoticeUnless(ctx context.Context, text string, settled func() bool) bool {
	if w.manualChatFree(ctx) && !w.nativeChatShown() {
		return false
	}
	return w.sayNotice(ctx, text, settled) != 0
}

// manualNotTypedNote is what the owner is told when a request he made on
// another surface was left in the Marshal's inbox instead of being typed
// into his Manual chat.
func manualNotTypedNote(what string) string {
	return what + " waits in the Marshal's inbox. To have it picked up now, say \"read your inbox\" in the Marshal chat."
}

// sayAs returns the message's echo id, 0 when nothing was taken.
func (w *Workspace) sayAs(ctx context.Context, text string, runtime bool) int {
	return w.saySettled(ctx, text, runtime, nil)
}

func (w *Workspace) sayNotice(ctx context.Context, text string, settled func() bool) int {
	return w.saySettled(ctx, text, true, settled)
}

func (w *Workspace) saySettled(ctx context.Context, text string, runtime bool, settled func() bool) int {
	text = strings.TrimSpace(cleanBoard(text))
	if text == "" {
		return 0
	}
	if runtime {
		text = toldWays(text)
	}
	turn := chattransport.NewTurn(text)
	turn.Owner = !runtime
	return w.sayItem(turn, nil, settled)
}

// sayTurn takes one message for the Marshal and queues it: messages reach the
// chat in the order they were taken, each once. delivery can bind a request
// notice to the lifetime of the waiting request; ordinary owner messages and
// notices stay in the workspace queue.
func (w *Workspace) sayTurn(_ context.Context, turn chattransport.Turn, delivery context.Context) int {
	return w.sayItem(turn, delivery, nil)
}

func (w *Workspace) sayItem(turn chattransport.Turn, delivery context.Context, settled func() bool) int {
	if delivery != nil && delivery.Err() != nil || settled != nil && settled() {
		return 0
	}
	w.chat.mu.Lock()
	tr, launch := w.chat.tr, w.chat.launchGeneration
	w.chat.mu.Unlock()
	text, runtime := turn.Text, !turn.Owner
	w.say.mu.Lock()
	w.say.next++
	id := w.say.next
	w.say.mu.Unlock()
	now := time.Now()
	item := sayItem{id: id, launch: launch, messageID: turn.ID, turn: turn, at: now, delivery: delivery, settled: settled}

	// A runtime notice is not a chat message: it is one Activity line. Only a
	// notice whose line was really written stays out of the chat.
	// The line of a note that may still be dropped comes when it is sent.
	folded := settled != nil || runtime && w.noticeActivity(text)
	if !runtime {
		w.markMarshalAnswered()
	}
	if tr == nil {
		reason, why := "no Marshal chat is open", "no Marshal chat is open; /marshal chat starts one"
		if runtime {
			// Nothing the owner typed is lost: the notice is not theirs.
			w.sayNote(item.echo(sayFailed, reason))
			return id
		}
		if p := w.marshalStartWhy.Load(); p != nil && *p != "" {
			why = *p
		}
		if w.noCodingCLI() {
			reason, why = "no coding CLI is installed", "no coding CLI is installed"
		}
		w.sayNote(item.echo(sayFailed, reason))
		// The text goes back in the composer: nothing typed is lost.
		w.composer.SetText(text)
		w.say.open.Store(true)
		notSent := "Not sent: the Marshal chat is not running (" + why + ")"
		if strings.Contains(why, app.NoStrongModel+"planner") {
			// The check card handles this refusal. An error overlay would
			// take Tab away from the card and stay after a successful retry.
			w.setOutput("Not sent. Check your engine to find a working model. Your message is still here.", false)
			return id
		}
		w.setOutput(notSent+". Your text is back in the line below for a retry.", true)
		return id
	}
	if !runtime {
		path, err := savePasteIntent(w.providerRoot(), turn)
		if err != nil {
			w.sayNote(item.echo(sayFailed, err.Error()))
			w.composer.SetText(text)
			w.say.open.Store(true)
			w.memoryAnswer("Not sent: your message could not be saved: "+err.Error(), true)
			return id
		}
		item.outboxPath = path
		w.confirmRequirementsFromChat(text, now)
	}
	if !folded {
		role, visible := chat.You, text
		if runtime {
			role, visible = chat.Note, nativeChatVisibleText(text)
		}
		w.chat.mu.Lock()
		if runtime || item.launch >= w.say.firstLaunch && w.say.switching == 0 {
			w.chat.view.ScrollEnd()
			w.chat.view.Append(chat.Entry{Role: role, At: now, Text: visible})
			if !runtime {
				w.drawSavedGoalLocked(text, now)
			}
		}
		w.chat.mu.Unlock()
	}
	busy := w.marshalAnswering(tr)
	w.say.mu.Lock()
	state := saySending
	if busy || len(w.say.pending) > 0 {
		state = sayQueued
	}
	w.say.mu.Unlock()
	w.sayNote(item.echo(state, ""))
	if busy && !runtime {
		w.memoryAnswer(sayWaitsNote, false)
	}
	w.say.mu.Lock()
	w.say.pending = append(w.say.pending, item)
	start := !w.say.running
	w.say.running = true
	w.say.mu.Unlock()
	// Once taken, a message belongs to the workspace, not to the caller: a
	// caller that hands over a short-lived context (a background task that
	// ends as soon as the message is queued) must not stop it from being sent.
	if start && !w.startBackground(w.workers.context(), w.deliverSaid) {
		w.dropSaid()
	}
	return id
}

// marshalAnswering reports whether tr still runs a turn. Whose message
// started the running turn decides what the Marshal may do in it, so a
// waiting message is not even tried before that turn has ended.
func (w *Workspace) marshalAnswering(tr chattransport.Transport) bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return tr != nil && w.chat.tr == tr && w.chat.turnRunning
}

// leaveSaidConversation retires the current launch before closing it. The
// deliverer alone settles the queue: a send already in progress may succeed.
func (w *Workspace) leaveSaidConversation() {
	w.chat.mu.Lock()
	w.say.firstLaunch = w.chat.launchGeneration + 1
	w.chat.mu.Unlock()
	w.holdLeftMessages()
}

// An attached window can learn of a switch before its command returns.
// Hold delivery across that gap. A refused choice leaves the queue alone.
func (w *Workspace) holdSaidForChoice() func() {
	w.chat.mu.Lock()
	launch := w.chat.launchGeneration
	view, _ := w.chat.tr.(*clientChat)
	w.say.switching++
	w.chat.mu.Unlock()
	return func() {
		// The host may have switched even if this window timed out
		// waiting for the replacement view.
		changed := view != nil && loadChatBinding(w.providerRoot()).Conversation != view.conversation
		w.chat.mu.Lock()
		if changed || w.chat.launchGeneration != launch {
			w.say.firstLaunch = max(w.say.firstLaunch, launch+1)
		}
		w.say.switching--
		var typed []sayItem
		if w.say.switching == 0 {
			typed, w.say.choosing = w.say.choosing, nil
		}
		opened := w.chat.tr != nil && w.chat.launchGeneration != launch
		w.chat.mu.Unlock()
		if len(typed) > 0 {
			w.postUI(w.workers.context(), func() { w.sayChosen(typed, opened) })
		}
	}
}

// deliverSaid sends the queued messages, oldest first, each when the Marshal
// is free, and ends with the queue.
func (w *Workspace) deliverSaid(ctx context.Context) {
	var closed time.Time // since when no chat has been running
	for {
		w.say.mu.Lock()
		if len(w.say.pending) == 0 {
			w.say.running = false
			w.say.mu.Unlock()
			return
		}
		w.say.mu.Unlock()
		open := w.chatNow()
		hosted, busy := hostedConversation(open) != "", w.marshalAnswering(open)
		w.say.mu.Lock()
		item := w.say.readyLocked(hosted, busy) // only this goroutine takes one off
		w.say.mu.Unlock()
		if item.delivery != nil && item.delivery.Err() != nil {
			// The request this notice was about is over.
			w.popSaid(item)
			w.forgetSaid(item.id)
			continue
		}
		w.chat.mu.Lock()
		tr := w.chat.tr
		stale := item.turn.Owner && item.launch < w.say.firstLaunch
		held := item.turn.Owner && w.say.switching != 0
		w.chat.mu.Unlock()
		if stale {
			w.popSaid(item)
			w.saidRefused(item, "you changed conversations")
			continue
		}
		if held || w.chatBinding.modeChanging() {
			// Wait for the choice to settle. A mode change carries the
			// message forward, an explicit conversation switch does not.
		} else if tr == nil {
			// The chat closed while the message waited. A provider or mode
			// change starts another one shortly.
			if closed.IsZero() {
				closed = time.Now()
				w.sayNote(item.echo(sayQueued, "no Marshal chat is open"))
			}
			if time.Since(closed) > sayGiveUp {
				w.popSaid(item)
				w.saidRefused(item, "no Marshal chat is open")
				continue
			}
		} else if closed = (time.Time{}); item.turn.Owner && hostedConversation(tr) != "" || !w.marshalAnswering(tr) {
			if item.settled != nil && item.settled() {
				w.popSaid(item)
				w.forgetSaid(item.id)
				continue
			}
			notes, turn := w.notesTogether(item)
			waits := w.marshalAnswering(tr)
			w.chat.mu.Lock()
			if w.chat.tr == tr {
				w.chat.view.SetThinking(true)
			}
			w.chat.mu.Unlock()
			receipt := w.sendMarshalChat(ctx, tr, turn)
			if receipt.State != app.ChatAccepted && !w.marshalAnswering(tr) {
				w.chat.mu.Lock()
				if w.chat.tr == tr {
					w.chat.view.SetThinking(false)
				}
				w.chat.mu.Unlock()
			}
			switch {
			case receipt.State == app.ChatAccepted:
				for _, item := range notes {
					w.popSaid(item)
					w.settleSaid(item)
					if item.settled != nil {
						w.noticeActivity(item.turn.Text)
					}
					echo := item.echo(saySent, "")
					if waits {
						echo.State, echo.handed = sayQueued, true
					}
					w.sayNote(echo)
				}
				continue
			case ctx.Err() != nil && receipt.State == app.ChatRefused:
				w.dropSaid()
				return
			case receipt.State == app.ChatRefused && (errors.Is(receipt.Err, chattransport.ErrTurnBusy) || errors.Is(receipt.Err, errChatClosed)):
				// Another message was faster, or the chat was replaced.
			case receipt.State == app.ChatRefused:
				for _, item := range notes {
					w.popSaid(item)
					w.saidRefused(item, w.sayReason(receipt.Err))
				}
				continue
			default:
				for _, item := range notes {
					w.popSaid(item)
					w.saidUncertain(item, w.sayReason(receipt.Err))
				}
				continue
			}
		}
		t := time.NewTimer(sayPoll)
		select {
		case <-ctx.Done():
			t.Stop()
			w.dropSaid()
			return
		case <-t.C:
		}
	}
}

// popSaid takes item off the queue.
func (w *Workspace) popSaid(item sayItem) {
	w.say.mu.Lock()
	w.say.pending = slices.DeleteFunc(w.say.pending, func(have sayItem) bool { return have.id == item.id })
	w.say.mu.Unlock()
}

// forgetSaid removes the echo of a message that is no longer needed.
func (w *Workspace) forgetSaid(id int) {
	w.say.mu.Lock()
	w.say.echo = slices.DeleteFunc(w.say.echo, func(e sayEcho) bool { return e.id == id })
	w.say.mu.Unlock()
	w.requestRepaint()
}

// settleSaid drops the saved copy of a message that has another keeper now:
// the provider, the chat's own outbox or the owner's input line.
func (w *Workspace) settleSaid(item sayItem) {
	if item.outboxPath == "" {
		return
	}
	if err := completePasteIntent(item); err != nil {
		w.RecordActivity("Chat outbox: " + err.Error())
		return
	}
	_ = os.Remove(item.outboxPath)
}

func (w *Workspace) sayReason(err error) string {
	return providerDiagnostic(err.Error(), w.GetUIState().KnownSecrets)
}

// saidRefused reports a message that certainly did not reach the Marshal. The
// owner's text goes back in an empty input line; otherwise it stays saved.
func (w *Workspace) saidRefused(item sayItem, why string) {
	w.sayNote(item.echo(sayFailed, why))
	w.postUI(w.workers.context(), func() {
		if !item.turn.Owner {
			w.memoryAnswer("Marshal's notice did not reach the Marshal chat: "+why, true)
			return
		}
		where := "/view chat pending shows its saved text."
		// Keep a previous conversation's text out of the new input. It
		// stays in the outbox until the owner explicitly resolves it.
		w.chat.mu.Lock()
		stale := item.launch < w.say.firstLaunch
		w.chat.mu.Unlock()
		if !stale && w.composer != nil && w.composer.Text() == "" {
			w.composer.SetText(item.turn.Text)
			w.say.open.Store(true)
			w.settleSaid(item)
			where = "Your text is back in the line below."
		}
		w.memoryAnswer("Your message was not sent: "+why+". "+where, true)
	})
}

// saidUncertain reports a message that may have reached the Marshal. Nothing
// sends it again; its text stays under /view chat pending.
func (w *Workspace) saidUncertain(item sayItem, why string) {
	w.sayNote(item.echo(sayFailed, "not known whether it arrived: "+why))
	if !item.turn.Owner {
		w.memoryAnswer("It is not known whether Marshal's notice reached the Marshal chat: "+why, true)
		return
	}
	w.restoreStructuredTurn(item.turn, "not known whether it arrived: "+why)
	w.memoryAnswer("It is not known whether your message reached the Marshal: "+why, true)
}

// dropSaid ends a deliverer that was stopped: the queue is released, so a
// later message starts a new deliverer, and each waiting message shows as
// not sent in plain words instead of "sending" forever. The owner's text
// stays saved.
func (w *Workspace) dropSaid() {
	w.say.mu.Lock()
	left := w.say.pending
	w.say.pending = nil
	w.say.running = false
	w.say.mu.Unlock()
	for _, item := range left {
		w.sayNote(item.echo(sayFailed, "MARSHAL stopped before it was sent"))
	}
}

// errChatBusy is a chat that cannot take a message yet; nothing was sent.
var errChatBusy = errors.New("the Marshal chat is busy")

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

// sayPane was the terminal window of a chat Marshal did not draw. There is no
// such chat any more. The last caller's change removes it.
func (w *Workspace) sayPane() string { return "" }

// terminalChatPromptKind was the question open in that window: the drawn chat
// brings each question as a card. The last caller's change removes it.
func (w *Workspace) terminalChatPromptKind() (string, bool) { return "", false }

// chatWait names a provider prompt that only the owner can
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
