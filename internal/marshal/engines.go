package marshal

import (
	"context"
	"slices"
	"sync"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
)

// How an engine is used as the settings say: which ones are switched off, and with
// which account each one works.

// usable are the engines that are not switched off. It takes the place of
// r.engines.Engines wherever an engine is offered or chosen.
func (r *root) usable() []engines.Engine {
	now, _ := r.settings.Values()
	return slices.DeleteFunc(slices.Clone(r.engines.Engines()), func(e engines.Engine) bool {
		return slices.Contains(now.EnginesOff, e.Name)
	})
}

// accounts are the chosen accounts by engine. One that is not here is the usual one.
func (r *root) accounts() map[string]string {
	now, _ := r.settings.Values()
	return now.Accounts
}

// accountOf is the account that an engine works with.
func (r *root) accountOf(engine string) engines.Account {
	chosen := r.accounts()[engine]
	for _, a := range r.engines.Accounts() {
		if a.Engine == engine && (a.ID == chosen || chosen == "" && a.Usual) {
			return a
		}
	}
	return engines.Account{Engine: engine, ID: chosen, SignIn: engines.SignInUnknown}
}

// openSession opens an engine as the settings say. chat is true only for a
// conversation: no other session gets the services of the Claude account.
func (r *root) openSession(ctx context.Context, o engines.Order, chat bool, say func(line string)) (engines.Session, *engines.Failure) {
	now, _ := r.settings.Values()
	if slices.Contains(now.EnginesOff, o.Engine) {
		return "", &engines.Failure{Text: "This engine is switched off in Settings. Switch it on there, or choose another one."}
	}
	o.Account, o.Services = now.Accounts[o.Engine], chat && now.ClaudeServices
	return r.engines.OpenTelling(ctx, o, say)
}

// otherEngines are those that could go on when the limit of one is reached.
func (r *root) otherEngines(engine string) []conversation.OtherEngine {
	var all []conversation.OtherEngine
	for _, e := range r.usable() {
		if a := r.accountOf(e.Name); e.Found && e.Name != engine && a.SignIn == engines.SignedIn && !a.Full {
			all = append(all, conversation.OtherEngine{ID: e.Name, Title: e.Title})
		}
	}
	return all
}

// talks are the last sessions that conversations opened. An engine tells its own
// functions only of an open one.
type talks struct {
	mu             sync.Mutex
	ofConversation map[string]engines.Session
	ofEngine       map[string]engines.Session
}

func (t *talks) opened(conversation, engine string, s engines.Session) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ofEngine == nil {
		t.ofConversation, t.ofEngine = map[string]engines.Session{}, map[string]engines.Session{}
	}
	t.ofConversation[conversation], t.ofEngine[engine] = s, s
}

func (r *root) functionsOf(engine string) []engines.Function {
	r.talks.mu.Lock()
	s, is := r.talks.ofEngine[engine]
	r.talks.mu.Unlock()
	if !is {
		return nil
	}
	return r.engines.Functions(s)
}

// toldEvent is an event of a reply, or the engine's own functions when they are set.
type toldEvent struct {
	conversation.Event
	functions []engines.Function
}

// withFunctions puts the engine's own functions before the end of a reply: by then the
// engine has told them.
func (r *root) withFunctions(in <-chan conversation.Event) <-chan toldEvent {
	out := make(chan toldEvent)
	go func() {
		defer close(out)
		for e := range in {
			if e.Kind == conversation.Finished {
				r.talks.mu.Lock()
				s, is := r.talks.ofConversation[e.Conversation]
				r.talks.mu.Unlock()
				if is {
					if all := r.engines.Functions(s); len(all) > 0 {
						out <- toldEvent{conversation.Event{Conversation: e.Conversation}, all}
					}
				}
			}
			out <- toldEvent{Event: e}
		}
	}()
	return out
}
