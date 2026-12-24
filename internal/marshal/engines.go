package marshal

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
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
	if r.off(o.Engine) {
		return "", &engines.Failure{Text: "This engine is switched off in Settings. Switch it on there, or choose another one."}
	}
	now, _ := r.settings.Values()
	o.Account, o.Services = cmp.Or(o.Account, now.Accounts[o.Engine]), chat && now.ClaudeServices
	o.ToolTitle = r.toolTitle
	s, failure := r.engines.OpenTelling(ctx, o, say)
	if failure == nil {
		// So that "conversations from elsewhere" does not list it. The work goes on without it.
		_ = r.opened.OwnSession(toWebEngineID(o.Engine), r.engines.EngineID(s))
	}
	return s, failure
}

// unreadChoices is a sentence for the user when the settings of the account or of the
// engines that are switched off cannot be read. A conversation starts all the same.
func (r *root) unreadChoices() string {
	if _, err := r.settings.Values(); err == nil {
		return ""
	}
	unread := func(id string) bool {
		user, is, err := r.project.GetUser(settingKind, id)
		here, too, failed := r.opened.Get(settingKind, id)
		return err != nil || failed != nil || is && !json.Valid(user.Bytes) || too && !json.Valid(here.Bytes)
	}
	switch account, off := unread("accounts"), unread("engines"); {
	case account && off:
		return "Marshal could not read in Settings which account you chose and which engines are switched off, so it uses the usual account, and every engine can be used."
	case account:
		return "Marshal could not read in Settings which account you chose, so it uses the usual one."
	case off:
		return "Marshal could not read in Settings which engines are switched off, so every engine can be used."
	}
	return ""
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

// takeOver are the other accounts of an engine, then the other engines, that could go on
// when the limit of an account is reached. An empty account is the one of the settings.
func (r *root) takeOver(engine, account string) []conversation.OtherEngine {
	var all []conversation.OtherEngine
	usual := r.accountOf(engine).ID
	for _, a := range r.engines.WithRoom(engine, cmp.Or(account, usual)) {
		one := conversation.OtherEngine{ID: engine, Account: a.ID, Title: a.Title + " (" + cmp.Or(a.Email, a.Name) + ")"}
		if a.ID == usual {
			one.Account = "" // then it follows the settings again
		}
		all = append(all, one)
	}
	return append(all, r.otherEngines(engine)...)
}

// accountHere is the account that a conversation chose, "" when it is gone.
func (r *root) accountHere(engine, account string) string {
	if slices.ContainsFunc(r.engines.Accounts(), func(a engines.Account) bool { return a.Engine == engine && a.ID == account }) {
		return account
	}
	return ""
}

// talks are the last sessions that conversations opened. An engine tells its own
// functions only of an open one.
type talks struct {
	look chan struct{} // one of them may be in another permission mode; see followModes

	mu             sync.Mutex
	ofConversation map[string]*talk
	ofEngine       map[string]engines.Session
}

func newTalks() talks {
	return talks{look: make(chan struct{}, 1), ofConversation: map[string]*talk{}, ofEngine: map[string]engines.Session{}}
}

func (t *talks) opened(conversation, engine string, one *talk) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ofConversation[conversation], t.ofEngine[engine] = one, one.session
}

func (t *talks) all() map[string]*talk {
	t.mu.Lock()
	defer t.mu.Unlock()
	return maps.Clone(t.ofConversation)
}

// lookAgain can be called from anywhere and never waits.
func (t *talks) lookAgain() {
	select {
	case t.look <- struct{}{}:
	default:
	}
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
				t, is := r.talks.ofConversation[e.Conversation]
				r.talks.mu.Unlock()
				if is {
					if all := r.engines.Functions(t.session); len(all) > 0 {
						out <- toldEvent{conversation.Event{Conversation: e.Conversation}, all}
					}
				}
			}
			out <- toldEvent{Event: e}
		}
	}()
	return out
}
