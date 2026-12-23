package tui

import (
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

const chatCheckingBinding = "checking binding"

// The words for a chat whose session said something other than "running".
const (
	chatResumesOnMessage = "resumes on your next message"
	chatProviderError    = "provider error"
)

// chatSession is what the Marshal chat's own session last reported.
type chatSession struct {
	open   bool   // a chat is open; a message reaches it, resuming it if needed
	live   bool   // its session has not ended
	failed string // why it ended or did not start, when that was an error
	erred  string // the provider's error in the latest exchange
}

func (w *Workspace) chatSessionNow() chatSession {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if w.chat.tr == nil {
		if failed := w.chat.startFailed.Load(); failed != nil {
			return chatSession{failed: cleanBoard(providerDiagnostic(failed.err.Error(), nil))}
		}
		return chatSession{}
	}
	s := chatSession{open: true, live: w.nativeChatLiveLocked()}
	if reason, ok := strings.CutPrefix(w.chat.status, "failed"); ok {
		s.failed = cleanBoard(strings.Trim(reason, " ·"))
		if s.failed == "" {
			s.failed = "The Marshal chat stopped."
		}
	}
	if strings.HasPrefix(w.chat.status, chatProviderError) {
		// An error the provider got over is followed by its answer.
		for _, e := range slices.Backward(w.chat.view.Entries()) {
			if e.Role == chat.Error {
				s.erred = cleanBoard(e.Text)
			}
			if e.Role == chat.Error || e.Role == chat.Marshal || e.Role == chat.You {
				break
			}
		}
	}
	return s
}

// collectV2Chat fills the Marshal chat state (Chat, Requests, Marshal.ChatBound/InputClear/InputKnown) of the Board v2 view model. A field left at its zero
// value renders as "not known yet".
//
// It reads only what the Board already holds: what the chat's session last
// reported, the live lease, and the record of requests the Board sent.
func (w *Workspace) collectV2Chat(b *vm.Board) {
	session := w.chatSessionNow()
	usable := session.open && session.failed == ""
	bound, bindingKnown := false, true
	if usable {
		if w.attachedWindow() {
			// The host has the binding. This window draws the chat only while
			// the host runs it.
			bound = true
		} else {
			bound, bindingKnown = w.boardChatAuthorityBound()
		}
	}
	// The chat's input is Marshal's own; nothing typed there holds a message back.
	inputClear, inputKnown := usable, usable

	c := &w.chatBinding
	c.mu.Lock()
	view := vm.Chat{Bound: bound, Restarts: c.restarts, ReboundAt: c.reboundAt, Resent: c.resent, InputClear: inputClear, InputKnown: inputKnown, Answered: c.answered}
	restarting := c.restarts > 0 && c.restartAt.After(c.reboundAt) && bindingKnown && !bound
	view.Error = c.failure
	blocked := c.blocked
	requests := make([]vm.Request, 0, len(c.requests))
	for i := len(c.requests) - 1; i >= 0; i-- { // newest first
		r := c.requests[i]
		req := vm.Request{Sent: r.sent, What: r.what, Answer: r.answer, Tone: requestTone(r.answer)}
		if !r.answeredAt.IsZero() {
			req.Latency = r.answeredAt.Sub(r.sent).Round(time.Second)
		}
		requests = append(requests, req)
	}
	c.mu.Unlock()

	switch {
	case session.failed != "" || view.Error != "" && !usable && !restarting:
		view.Stage, view.Error = "failed", firstNonEmpty(view.Error, session.failed)
	case restarting:
		view.Stage = "restarting"
	case !usable:
		view.Stage = ""
	case !bindingKnown:
		view.Stage = chatCheckingBinding
	case blocked == chatQueuedUnsent:
		view.Stage = "sending"
	case blocked == chatQueuedOwnerInput:
		view.Stage = "waiting on your input"
	case !bound:
		view.Stage = "not bound"
	case !session.live:
		view.Stage = chatResumesOnMessage
	case session.erred != "":
		view.Stage, view.Error = chatProviderError, session.erred
	default:
		view.Stage = "live"
	}
	b.Chat = view
	b.Requests = requests
	b.Marshal.ChatBound = bound
	b.Marshal.InputClear = view.InputClear
	b.Marshal.InputKnown = inputKnown
}

// requestTone colours a request's answer.
func requestTone(answer string) vm.Tone {
	switch answer {
	case "allow":
		return vm.ToneOK
	case "decline":
		return vm.ToneWarn
	case "expired":
		return vm.ToneBad
	case "pending":
		return vm.ToneInfo
	}
	return vm.ToneNone
}
