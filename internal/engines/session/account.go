package session

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/wire"
)

// slowly is how long an engine may need for its account after it was asked.
const slowly = 4 * time.Second

// Account is whose sign-in the engine uses, in its own words. A field that it does
// not tell is empty.
type Account struct{ Email, Plan string }

type accountStatus struct {
	State    string `json:"state"`
	Accounts []struct {
		Label  string `json:"label"`
		Email  string `json:"email"`
		Active *bool  `json:"active"`
	} `json:"accounts"`
}

// accountIs takes in what the engine says about the sign-in, which is always the
// whole of it. Session.mu is held.
func (s *Session) accountIs(in accountStatus) {
	if in.State != "authenticated" && in.State != "unauthenticated" && in.State != "not_required" {
		return // it does not know yet
	}
	s.account = Account{}
	for i, one := range in.Accounts {
		if i == 0 || one.Active != nil && *one.Active {
			s.account = Account{Email: oneLine(one.Email, 200), Plan: plain(one.Label, 80)}
		}
	}
	if s.account.Plan == s.account.Email {
		s.account.Plan = ""
	}
	s.signed(in.State != "unauthenticated")
	select {
	case s.news <- struct{}{}:
	default:
	}
}

// AskAccount asks the engine for the sign-in, which Order.SignedIn is then told. An
// engine that has no answer for it is not asked.
func (s *Session) AskAccount(ctx context.Context) {
	s.mu.Lock()
	can := s.can.account
	s.accountRevision++
	revision := s.accountRevision
	select {
	case <-s.news:
	default:
	}
	s.mu.Unlock()
	if !can {
		return
	}
	raw, err := s.client.Call(ctx, "auth/status", struct{}{})
	var in accountStatus
	if err != nil || json.Unmarshal(raw, &in) != nil {
		return
	}
	s.mu.Lock()
	if revision != s.accountRevision {
		s.mu.Unlock()
		return
	}
	s.accountIs(in)
	s.mu.Unlock()
	if in.State != "unknown" {
		return
	}
	late := time.NewTimer(slowly)
	defer late.Stop()
	select {
	case <-s.news:
	case <-late.C:
	case <-s.over:
	case <-ctx.Done():
	}
}

// TellsLimits reports whether the engine can tell the limits of the account at all.
func (s *Session) TellsLimits() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.can.quota
}

// Early reports whether an engine tells its account and its limits without a session,
// so that Order.Look is enough for them.
func Early(engine string) bool { return kinds[engine].early }

// browser says that a program can hand an address to the browser of the user and end.
// On Linux the browser can become a child of the adapter: it would end with it, and it
// does not find the screen in the few variables that the adapter gets.
const browser = runtime.GOOS == "darwin"

// SignsIn reports whether the adapter of an engine has a sign-in that it does by
// itself on this computer, without a terminal.
func SignsIn(engine string) bool { return browser && len(kinds[engine].ways) > 0 }

// SignInPage is the page that explains the sign-in of an engine, and what a button to
// it says.
func SignInPage(engine string) (label, page string) {
	k := kinds[engine]
	return "How to sign in to " + k.title, k.signInPage
}

// NoSignIn is what to tell instead when SignsIn is false, and nil when it is true.
func NoSignIn(engine string) error {
	if SignsIn(engine) {
		return nil
	}
	return kinds[engine].noSignIn()
}

func (k kind) noSignIn() *Problem {
	return &Problem{Text: "Marshal cannot start the sign-in of " + k.title + " here.", Label: "How to sign in to " + k.title, Page: k.signInPage}
}

// SignIn starts the sign-in of the engine, which opens the user's browser, and waits
// for its end. The end of ctx gives it up. The error is a *Problem or the end of ctx.
func (s *Session) SignIn(ctx context.Context) error {
	s.mu.Lock()
	way := ""
	for _, one := range s.kind.ways {
		if way == "" && slices.Contains(s.can.ways, one) {
			way = one
		}
	}
	s.mu.Unlock()
	if way == "" {
		return s.kind.noSignIn()
	}
	_, err := s.client.Call(ctx, "authenticate", map[string]string{"methodId": way})
	var refused *wire.Error
	switch {
	case err == nil:
		s.mu.Lock()
		s.account = Account{} // of whoever was signed in before
		s.signed(true)
		s.mu.Unlock()
		return nil
	case ctx.Err() != nil:
		return ctx.Err() // the caller ends the adapter, and the sign-in with it
	case errors.As(err, &refused):
		text := "The sign-in to " + s.kind.title + " was not finished."
		if refused.Code != wire.NotSignedIn {
			text = s.refusal(refused).text
		}
		return &Problem{Text: text, SignIn: true, Label: "How to sign in to " + s.kind.title, Page: s.kind.signInPage}
	}
	return &Problem{Text: s.kind.title + " ended before the sign-in was finished.", Adapter: true}
}

// Group is the group of models of an engine that share one limit with a model. It is ""
// when the engine has no such groups, or the model is not known.
func Group(engine, model string) string {
	if of := kinds[engine].group; of != nil {
		return of(model)
	}
	return ""
}

// Groups are the groups that every account of an engine has; mostly there are none.
func Groups(engine string) []string { return kinds[engine].groups }
