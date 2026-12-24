package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// A model of another engine, chosen in the conversation on the page: that engine
// becomes the Marshal, the conversation goes on with it, and then the model is
// chosen there.

const (
	webEngineOpens = 90 * time.Second // for the new engine's conversation
	webEngineLooks = 300 * time.Millisecond
	webEngineKept  = 16 // answers that can be asked for again
)

// webEngineSwitch is one such request and, once done is closed, its answer.
type webEngineSwitch struct {
	request, conversation, provider, model string

	done  chan struct{}
	reply webboard.ProviderReply
	err   error
}

func (s *webEngineSwitch) finished() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// webSwitchEngine answers webboard.ProviderControl.Switch. The work outlives the
// request of the page: the page asks again with the same ID, also after the
// Board shows the new engine's conversation, and nothing is done twice.
func (w *Workspace) webSwitchEngine(ctx context.Context, conversation, request, provider, name string, shown bool) (webboard.ProviderReply, bool, error) {
	s := &w.webEngines
	s.mu.Lock()
	at := slices.IndexFunc(s.switches, func(run *webEngineSwitch) bool { return run.request == request })
	var run *webEngineSwitch
	switch {
	case at >= 0:
		run = s.switches[at]
		if run.conversation != conversation || run.provider != provider || run.model != name {
			s.mu.Unlock()
			return webboard.ProviderReply{}, true, fmt.Errorf("%w: this request was used for another choice", model.ErrConflict)
		}
	case !shown || w.currentMarshalProvider() == provider:
		s.mu.Unlock()
		return webboard.ProviderReply{}, false, nil
	case slices.ContainsFunc(s.switches, func(run *webEngineSwitch) bool { return !run.finished() }):
		s.mu.Unlock()
		return webboard.ProviderReply{}, true, fmt.Errorf("%w: another engine is being started. Wait for it", model.ErrConflict)
	default:
		run = &webEngineSwitch{request: request, conversation: conversation, provider: provider, model: name, done: make(chan struct{})}
		if !w.startBackground(w.workers.context(), func(ctx context.Context) {
			defer close(run.done)
			run.reply, run.err = w.changeEngineAndModel(ctx, run)
		}) {
			s.mu.Unlock()
			return webboard.ProviderReply{}, true, fmt.Errorf("%w: Marshal is closing", model.ErrUnavailable)
		}
		s.switches = append(s.switches, run)
		if len(s.switches) > webEngineKept {
			s.switches = slices.Delete(s.switches, 0, 1)
		}
	}
	s.mu.Unlock()
	select {
	case <-run.done:
		return run.reply, true, run.err
	case <-ctx.Done():
		return webboard.ProviderReply{Status: "pending", Text: "Not finished yet."}, true, nil
	}
}

func (w *Workspace) changeEngineAndModel(ctx context.Context, run *webEngineSwitch) (webboard.ProviderReply, error) {
	engine := marshalDisplayName(run.provider)
	// The model is checked before anything of this conversation is touched.
	name := w.webTalkedModel(run.provider, run.model)
	if name == "" {
		look, cancel := context.WithTimeout(ctx, webEngineWait)
		catalog, err := webEngineCatalog(look, w, run.provider)
		cancel()
		if err != nil {
			return webboard.ProviderReply{}, fmt.Errorf("%w: %s could not say which models it offers, so nothing was changed", model.ErrUnavailable, engine)
		}
		for _, m := range catalog.Models {
			if m.ID == run.model {
				name = cmp.Or(m.Name, m.ID)
			}
		}
	}
	if name == "" {
		return webboard.ProviderReply{}, fmt.Errorf("%w: %s does not offer this model now", model.ErrInvalid, engine)
	}
	if _, err := w.switchMarshalEngine(ctx, run.provider, false); err != nil {
		if w.currentMarshalProvider() == run.provider {
			// The engine is chosen, but its conversation did not start.
			return webboard.ProviderReply{}, fmt.Errorf("%w: %s", model.ErrUnavailable, webSentence(err))
		}
		return webboard.ProviderReply{}, fmt.Errorf("%w: %s", model.ErrConflict, webSentence(err))
	}
	defer w.requestRepaint()
	if err := webStartChat(w, byOwner(ctx)); err != nil {
		return webboard.ProviderReply{}, fmt.Errorf("%w: %s is your Marshal now, but its conversation did not start. %s", model.ErrUnavailable, engine, webSentence(err))
	}
	done := webboard.ProviderReply{Status: "done"}
	conversation, facts := w.awaitEngineConversation(ctx, run)
	if facts == nil {
		done.Text = engine + " is your Marshal now. It has not said which models it has here, so it answers with its own choice."
		return done, nil
	}
	pick := matchingChoice(facts.Model.Options, run.model, name)
	if pick == nil || pick.Forbidden != "" {
		done.Text, done.Current = engine+" is your Marshal now, but it does not offer "+name+" here. It answers with its own choice.", string(facts.Model.Current)
		if pick != nil {
			done.Text = engine + " is your Marshal now, but not with " + name + ": " + pick.Forbidden
		}
		return done, nil
	}
	done.Text, done.Current = engine+" is your Marshal now, with "+name+".", string(pick.ID)
	if facts.Model.Current == pick.ID {
		return done, nil
	}
	reply, err := w.settleConversation(ctx, conversation, control.ChooseModel{Model: pick.ID})
	if err != nil {
		done.Text, done.Current = engine+" is your Marshal now, but "+name+" could not be chosen: "+webSentence(err), string(facts.Model.Current)
		return done, nil
	}
	if reply.Facts != nil {
		done.Current = string(reply.Facts.Model.Current)
	}
	return done, nil
}

// matchingChoice finds the model that was picked in the conversation's own list,
// where an engine can name it in another way than in its catalog.
func matchingChoice(options []control.Choice, id, name string) *control.Choice {
	for _, same := range []func(control.Choice) bool{
		func(o control.Choice) bool { return string(o.ID) == id },
		func(o control.Choice) bool {
			return strings.EqualFold(o.Name, name) || strings.EqualFold(string(o.ID), name)
		},
	} {
		if at := slices.IndexFunc(options, same); at >= 0 {
			return &options[at]
		}
	}
	return nil
}

// awaitEngineConversation waits until the Board shows a conversation of the new
// engine that has said which models it has.
func (w *Workspace) awaitEngineConversation(ctx context.Context, run *webEngineSwitch) (string, *control.SessionFacts) {
	ctx, cancel := context.WithTimeout(ctx, webEngineOpens)
	defer cancel()
	for {
		src, ok := webEngineThread(w)
		if ok && src.Conversation != "" && src.Facts != nil &&
			canonicalNeutralProvider(string(src.Facts.Provider)) == run.provider && len(src.Facts.Model.Options) > 0 {
			return src.Conversation, src.Facts
		}
		select {
		case <-ctx.Done():
			return "", nil
		case <-time.After(webEngineLooks):
		}
	}
}

// webEngineThread is the conversation that the Board shows, and webStartChat opens
// the Marshal's chat unless it runs. Tests replace both.
var (
	webEngineThread func(*Workspace) (webboard.ThreadSource, bool)
	webStartChat    func(*Workspace, context.Context) error
)

// Set here, because a literal would be an initialization cycle.
func init() {
	webEngineThread = (*Workspace).webThreadSource
	webStartChat = (*Workspace).ensureMarshalChat
}
