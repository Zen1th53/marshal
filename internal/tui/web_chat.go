package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// What the page can do about the Marshal's conversation itself: try again to
// open one that did not start, begin a new one, and open an earlier one of
// another engine. They are the terminal's own commands, as presses.

const (
	webChatTarget = "conversation"
	webChatRetry  = "team/chat.retry"
	webChatNew    = "team/chat.new"
)

// webChatFailure is why the Marshal's conversation is not open, "" while it is
// or when nobody tried to open it.
func (w *Workspace) webChatFailure() string {
	chat := w.chatSessionNow()
	if chat.live {
		return ""
	}
	if chat.failed != "" {
		return chat.failed
	}
	if why := w.marshalStartWhy.Load(); why != nil {
		return *why
	}
	return ""
}

// webChatCapabilities offers a new conversation while nothing in the open one
// would be lost, and another try where the last one failed.
func (w *Workspace) webChatCapabilities(ctx context.Context) []webboard.SettingCapability {
	provider := w.currentMarshalProvider()
	if provider == "" || w.runtime == nil || w.marshalEngineHeld() != "" || w.workModeChoicePending(ctx) {
		return nil
	}
	m := w.marshalSession()
	m.mu.Lock()
	busy := m.marshalStepLocked()
	m.mu.Unlock()
	failure := w.webChatFailure()
	if busy || strings.Contains(failure, app.NoStrongModel+"planner") {
		return nil // the card that offers the engine's check comes first
	}
	conversation := loadChatBinding(w.providerRoot()).Conversation
	offer := func(op string) webboard.SettingCapability {
		return webboard.SettingCapability{Op: op, Target: webboard.Target{Kind: "team", ID: webChatTarget},
			AttemptID: teamDigest(op, provider, conversation, failure)}
	}
	caps := []webboard.SettingCapability{offer(webChatNew)}
	if failure != "" {
		caps = append(caps, offer(webChatRetry))
	}
	return caps
}

// webOpenChat is the effect of both.
func (w *Workspace) webOpenChat(ctx context.Context, op string) (string, error) {
	ctx = context.WithValue(ctx, commandSourceKey{}, commandSourceWeb)
	if op == webChatRetry {
		if _, err := webViewChat(w, ctx, nil); err != nil {
			return "", err
		}
		return "The conversation is open.", nil
	}
	before := loadChatBinding(w.providerRoot()).Conversation
	if _, err := webViewChat(w, ctx, []string{"new"}); err != nil {
		return "", err
	}
	if left := w.leftWaiting(ctx, before); left != "" {
		return webWords(left) + " A new conversation is open.", nil
	}
	return "A new conversation is open. The earlier one stays under Conversations.", nil
}

// webOpening is one press on Open in the list of conversations and, once done is
// closed, its answer.
type webOpening struct {
	request, shown, target string

	done  chan struct{}
	reply control.SessionReply
	err   error
}

func (o *webOpening) finished() bool {
	select {
	case <-o.done:
		return true
	default:
		return false
	}
}

// webOpeningKnown reports a request that opened a conversation from shown. The
// page asks for its answer also when the Board shows the opened one by then.
func (w *Workspace) webOpeningKnown(shown, request string) bool {
	s := &w.webEngines
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.openings, func(o *webOpening) bool { return o.request == request && o.shown == shown })
}

// webResume opens an earlier conversation. One of another engine makes that
// engine the Marshal first, in the same press. The work outlives the request of
// the page, and the same request is never carried out twice.
func (w *Workspace) webResume(ctx context.Context, shown, target, provider, request string) (control.SessionReply, error) {
	none := control.SessionReply{}
	provider = canonicalNeutralProvider(provider)
	s := &w.webEngines
	s.mu.Lock()
	at := slices.IndexFunc(s.openings, func(o *webOpening) bool { return o.request == request })
	var run *webOpening
	switch {
	case at >= 0:
		run = s.openings[at]
		if run.shown != shown || run.target != target {
			s.mu.Unlock()
			return none, fmt.Errorf("%w: this request was used for another conversation", model.ErrConflict)
		}
	case loadChatBinding(w.providerRoot()).Conversation != shown:
		s.mu.Unlock()
		return none, fmt.Errorf("%w: the open conversation changed, refresh the list", model.ErrConflict)
	case slices.ContainsFunc(s.openings, func(o *webOpening) bool { return !o.finished() }):
		s.mu.Unlock()
		return none, fmt.Errorf("%w: another conversation is being opened. Wait for it", model.ErrConflict)
	default:
		run = &webOpening{request: request, shown: shown, target: target, done: make(chan struct{})}
		if !w.startBackground(w.workers.context(), func(ctx context.Context) {
			defer close(run.done)
			run.reply, run.err = w.openWithEngine(ctx, target, provider)
			w.requestRepaint()
		}) {
			s.mu.Unlock()
			return none, fmt.Errorf("%w: Marshal is closing", model.ErrUnavailable)
		}
		s.openings = append(s.openings, run)
		if len(s.openings) > webEngineKept {
			s.openings = slices.Delete(s.openings, 0, 1)
		}
	}
	s.mu.Unlock()
	select {
	case <-run.done:
		return run.reply, run.err
	case <-ctx.Done():
		return control.SessionReply{State: control.Accepted}, nil // not finished yet
	}
}

func (w *Workspace) openWithEngine(ctx context.Context, target, provider string) (control.SessionReply, error) {
	changed := false
	if provider != "" && provider != canonicalNeutralProvider(w.currentMarshalProvider()) {
		_, err := w.switchMarshalEngine(ctx, provider, false)
		changed = canonicalNeutralProvider(w.currentMarshalProvider()) == provider
		if !changed {
			if err == nil {
				err = fmt.Errorf("%s did not become your Marshal", marshalDisplayName(provider))
			}
			return control.SessionReply{}, fmt.Errorf("%w: %s", model.ErrConflict, webSentence(err))
		}
		// With the engine chosen, the conversation it began by itself does not
		// matter: the one that was asked for is opened next.
	}
	reply, err := w.settleConversation(ctx, target, control.ResumeSession{})
	if err != nil && changed && webboard.ConversationRefused(err) {
		return reply, fmt.Errorf("%w: %s is your Marshal now, but this conversation could not be opened. %s", model.ErrUnavailable, marshalDisplayName(provider), webSentence(err))
	}
	return reply, err
}

// webViewChat opens the Marshal's conversation, a new one with "new". Tests
// replace it.
var webViewChat func(w *Workspace, ctx context.Context, args []string) (string, error)

// Set here, because a literal would be an initialization cycle.
func init() {
	webViewChat = func(w *Workspace, ctx context.Context, args []string) (string, error) {
		if len(args) == 0 {
			return w.startViewedChat(ctx)
		}
		return w.handleViewChat(ctx, args)
	}
}
