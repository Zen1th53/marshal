package engines

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/accounts"
	"github.com/Zen1th53/marshal/internal/engines/limits"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// signInWait is how long the user may take in the browser.
const signInWait = 10 * time.Minute

// Account is an account of an engine on this computer, with what the engine told last
// about it. Codex can have several; the other engines have one.
type Account struct {
	Engine, Title string // as in Engine
	ID            string // for Order.Account, Check and SignIn; it says nothing about its owner
	Name          string // for the screen, such as "~/.codex-2"; for an engine with one account its Title
	Usual         bool   // the one that is used when an order names none

	SignIn  SignIn
	Email   string    // with most of the name hidden; empty when it is not known
	Plan    string    // in the engine's words, such as "ChatGPT Plus"; empty when it is not known
	Checked time.Time // when SignIn was told; zero when it never was

	Limits []Limit // those that have not been reset since they were told
	// NoLimits is one sentence that says why Limits is empty, and "" when it is not.
	NoLimits string
	// TellsNone says that the engine offers no limits, so NoLimits is no failure and asking
	// again does not help. One that is used up is in Limits once it has refused a message.
	TellsNone bool
	Full      bool // a limit of the whole account is used up
}

func (a Account) key() string {
	if a.Usual {
		return ""
	}
	return a.ID
}

// key is one account of one engine. account is empty for the usual one.
type key struct{ engine, account string }

func (k key) String() string {
	if k.account == "" {
		return k.engine
	}
	return k.engine + "/" + k.account
}

// facts are what an engine told about an account. Head.mu guards them.
type facts struct {
	signIn      SignIn
	email, plan string
	identity    [32]byte  // distinguish addresses with the same masked spelling
	changed     time.Time // discard readings from before a change of sign-in

	checked    time.Time
	limits     []limits.Limit
	askedAt    time.Time // start of the latest completed check
	unreadable bool
	limitsAt   time.Time
	mute       bool // the engine has no way to tell its limits
	silent     bool // it was asked for them and had none
	full       bool // it refused a message because of a limit
	fullAt     time.Time
	free       time.Time
	spent      map[string]spent // by the group of models whose limit it is; see groups.go
}

// factsOf needs Head.mu.
func (h *Head) factsOf(who key) *facts {
	if h.known == nil {
		h.known = map[key]*facts{}
	}
	if h.known[who] == nil {
		h.known[who] = &facts{signIn: SignInUnknown}
	}
	return h.known[who]
}

func (h *Head) signed(who key, in bool, a *session.Account) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.factsOf(who)
	was := f.signIn
	f.signIn, f.checked = SignedOut, time.Now()
	if in {
		f.signIn = SignedIn
	}
	if a != nil {
		email, plan := accounts.Masked(a.Email), accounts.Masked(a.Plan)
		identity := sha256.Sum256([]byte(a.Email))
		if f.email != "" && f.identity != identity { // another account, with limits of its own
			f.forgetLimits()
		}
		f.identity, f.email, f.plan = identity, email, plan
	}
	if !in || was == SignedOut {
		if !in {
			f.email, f.plan = "", ""
		}
		f.forgetLimits()
	}
}

func (f *facts) forgetLimits() {
	f.limits, f.full, f.spent = nil, false, nil
	f.limitsAt, f.changed = time.Time{}, time.Now()
	f.silent, f.unreadable = false, false
}

// usedUp keeps that an engine refused a message because of a limit of the account. That
// of one model leaves room for the others.
func (h *Head) usedUp(who key, l session.Limit, model string) {
	if l.Reached && l.Pool != "" && l.Pool == session.Group(who.engine, model) {
		h.groupUsedUp(who, l)
		return
	}
	if !l.Reached || !limits.Whole(l.Pool) || who.engine == "antigravity" && l.Pool == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.factsOf(who)
	f.full, f.fullAt, f.free = true, time.Now(), l.Resets
}

// answers keeps that an engine has answered, whatever it refused before.
func (h *Head) answers(who key, model string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.factsOf(who)
	f.full = false
	if group := session.Group(who.engine, model); group != "" {
		// An answer clears a refusal and supersedes older saved figures for this group.
		if f.spent == nil {
			f.spent = map[string]spent{}
		}
		now := time.Now()
		f.spent[group] = spent{now, now}
	}
}

// whose finds the account of an order, and the variables with which the engine uses
// it. An account that is not there is never replaced by another one.
func (h *Head) whose(engine, account string) (key, []string, error) {
	if account == "" {
		return key{engine: engine}, nil, nil
	}
	if engine != codex {
		if account == engine {
			return key{engine: engine}, nil, nil
		}
	} else {
		for _, a := range accounts.List(os.Environ()) {
			switch {
			case a.ID != account:
			case a.Usual:
				return key{engine: engine}, nil, nil
			default:
				return key{engine, account}, []string{accounts.Variable + "=" + a.Folder}, nil
			}
		}
	}
	return key{}, nil, accountGone
}

var accountGone = &session.Problem{Text: "The account that was chosen is not on this computer any more. Choose another one."}

// EarlierAccount is the ID of the Codex account that an earlier Marshal kept by the name of
// its folder, such as "~/.codex-2", or "" when it is not here. That Marshal hid the whole of
// an e-mail address in such a name; when the name then fits several folders it is "" too,
// because nobody but the user chooses an account. It looks at names only.
func (h *Head) EarlierAccount(name string) string { return accounts.Earlier(os.Environ(), name) }

const codex = "codex"

// Accounts lists the accounts of every engine, in the order of Engines, the usual one of
// an engine first. It looks at the names of folders and at what was told before, starts
// nothing and never waits for an engine.
func (h *Head) Accounts() (all []Account) {
	for _, e := range h.installed() {
		list := []accounts.Account{{ID: e.Engine, Name: e.Title, Usual: true}}
		if e.Engine == codex {
			if found := accounts.List(os.Environ()); len(found) > 0 {
				list = found
			}
		}
		for _, a := range list {
			one := Account{Engine: e.Engine, Title: e.Title, ID: a.ID, Name: a.Name, Usual: a.Usual, SignIn: SignInUnknown}
			h.mu.Lock()
			if f := h.known[key{e.Engine, one.key()}]; f != nil {
				one.fill(*f, time.Now())
				one.fillGroups(*f, h.groupsOf(key{e.Engine, one.key()}), time.Now())
			}
			h.mu.Unlock()
			if len(one.Limits) == 0 && one.NoLimits == "" {
				one.NoLimits = "Not asked yet."
			}
			all = append(all, one)
		}
	}
	return all
}

const (
	// lagging is how long after a refusal the figures of an engine can still be those from
	// before it.
	lagging = 2 * time.Minute
	// near is how far apart an engine can tell the time of one and the same reset.
	near = 10 * time.Minute
)

// refusedBy is the window whose limit refused the last message, by the time at which it is
// free again, or -1.
func (f facts) refusedBy() int {
	by, best := -1, near
	for i, l := range f.limits {
		if l.Pool != "" || l.Resets.IsZero() || f.free.IsZero() {
			continue
		}
		if apart := l.Resets.Sub(f.free).Abs(); apart < best {
			by, best = i, apart
		}
	}
	return by
}

func (a *Account) fill(f facts, now time.Time) {
	a.SignIn, a.Email, a.Plan, a.Checked = f.signIn, f.email, f.plan, f.checked
	if f.signIn == SignedOut {
		a.NoLimits = a.Title + " is not signed in with this account."
		return
	}
	past := func(at time.Time) bool { return !at.IsZero() && !at.After(now) }
	// A refusal counts until its time has come, or until figures that are surely later
	// say something else.
	refused := f.full && !(spent{f.fullAt, f.free}).over(now) && f.limitsAt.Before(f.fullAt.Add(lagging))
	by := -1
	if refused {
		by = f.refusedBy()
	}
	alone := refused && by < 0 &&
		!slices.ContainsFunc(f.limits, func(l limits.Limit) bool { return l.Pool == "" && l.Used >= 100 && !past(l.Resets) })
	when := "Told by " + a.Title + " when it refused a message"
	if alone {
		a.Full = true
		a.Limits = append(a.Limits, Limit{Engine: a.Engine, Title: a.Title, Name: "Usage limit", Used: 100, Resets: f.free, Source: when, Asked: f.fullAt})
	}
	for i, l := range f.limits {
		if f.mute {
			last := f.spent[l.Pool]
			if now.Sub(f.limitsAt) >= limits.FreshFor || last.at.After(f.limitsAt) || !last.over(now) {
				continue
			}
		}
		if past(l.Resets) || l.Window > 0 && now.Sub(f.limitsAt) >= l.Window {
			continue // the window that was told is over
		}
		if alone && l.Pool == "" {
			continue // one of these is wrong now, and nobody knows which
		}
		one := Limit{Engine: a.Engine, Title: a.Title, Name: l.Name, Used: l.Used, Window: l.Window, Resets: l.Resets,
			Pool: l.Pool, Source: "Told by " + a.Title, Asked: f.limitsAt}
		if f.mute {
			one.Source = "Saved Antigravity reading (account unverified)"
		}
		if i == by && l.Used < 100 {
			one.Used, one.Source, one.Asked = 100, when, f.fullAt
		}
		a.Limits = append(a.Limits, one)
		if l.Pool == "" && one.Used >= 100 {
			a.Full = true
		}
	}
	switch {
	case len(a.Limits) > 0:
	case f.unreadable:
		a.NoLimits, a.TellsNone = "Marshal could not read the saved Antigravity limits.", true
	case f.mute:
		a.NoLimits, a.TellsNone = a.Title+" does not report remaining limits over ACP.", true
	case f.silent:
		a.NoLimits = a.Title + " has not told its limits yet."
	case len(f.limits) > 0:
		a.NoLimits = "The limits that were told last are over. Ask again for the new ones."
	}
}

// WithRoom lists the other accounts of an engine that can take over from one: they are
// signed in and none of their limits is known to be used up. For an account that is gone,
// see Failure.AccountGone, they are all that can. What was told can be old;
// see Account.Checked and Limit.Asked. Nothing changes the account by itself: the user
// chooses, and the next session is opened with Order.Account.
func (h *Head) WithRoom(engine, account string) []Account {
	who, _, gone := h.whose(engine, account)
	return slices.DeleteFunc(h.Accounts(), func(a Account) bool {
		return a.Engine != engine || gone == nil && a.key() == who.account || a.SignIn != SignedIn || a.Full
	})
}

// look is one Check at a time for an account.
type look struct {
	mu   sync.Mutex
	over time.Time // when the last one ended
}

func (h *Head) lookAt(who key) *look {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.looks == nil {
		h.looks = map[key]*look{}
	}
	if h.looks[who] == nil {
		h.looks[who] = &look{}
	}
	return h.looks[who]
}

func (h *Head) account(who key) Account {
	for _, a := range h.Accounts() {
		if a.Engine == who.engine && a.key() == who.account {
			return a
		}
	}
	return Account{Engine: who.engine, ID: who.account, SignIn: SignInUnknown}
}

// Check asks an engine about one account now: whether it is signed in, as whom, and
// its limits. It sends no message. Where no session is open it starts the engine for
// it, which can install the adapter as OpenTelling does, and ends it again. To be
// signed out is an answer, not a failure. account is the ID of an Account, or empty for
// the usual one.
func (h *Head) Check(ctx context.Context, engine, account string) (Account, *Failure) {
	ctx, leave, ok := h.enter(ctx)
	if !ok {
		return Account{}, closing()
	}
	defer leave()
	who, _, err := h.whose(engine, account)
	if err != nil {
		return Account{}, h.failure(err, key{engine: engine})
	}
	began, at := time.Now(), h.lookAt(who)
	at.mu.Lock()
	defer at.mu.Unlock()
	if at.over.After(began) { // another one has just asked
		return h.account(who), nil
	}
	if one := h.openOf(who); one != nil {
		h.learn(ctx, one)
	} else if err := h.checkApart(ctx, who); err != nil {
		if now := h.account(who); now.SignIn == SignedOut && wantsSignIn(err) {
			at.over = time.Now()
			return now, nil
		}
		return h.account(who), h.failure(err, who)
	}
	if ctx.Err() != nil {
		return h.account(who), h.failure(ctx.Err(), who)
	}
	at.over = time.Now()
	return h.account(who), nil
}

func wantsSignIn(err error) bool {
	var problem *session.Problem
	return errors.As(err, &problem) && problem.SignIn
}

func (h *Head) checkApart(ctx context.Context, who key) error {
	one, err := h.apart(ctx, who, session.Early(who.engine))
	if err != nil {
		return err
	}
	h.learn(ctx, one)
	return one.end()
}

// openOf is an open session with an account.
func (h *Head) openOf(who key) *open {
	for _, one := range h.alive() {
		if one.who == who {
			return one
		}
	}
	return nil
}

// alive are the open sessions that still take messages. A session is asked without
// Head.mu, because it can hold its own lock while it tells the head something.
func (h *Head) alive() []*open {
	h.mu.Lock()
	all := slices.Collect(maps.Values(h.sessions))
	h.mu.Unlock()
	return slices.DeleteFunc(all, func(one *open) bool { return !one.talk.Alive() })
}

// SignIn starts the sign-in of an engine for one account, which opens the user's
// browser, and returns when it is done there. The end of ctx gives it up. It is for
// engines with Engine.SignsIn; for another one the Failure has a button to the page
// that explains it. Sessions that are open stay as they are. Afterwards the account is
// as Check tells it.
func (h *Head) SignIn(ctx context.Context, engine, account string) (Account, *Failure) {
	ctx, leave, ok := h.enter(ctx)
	if !ok {
		return Account{}, closing()
	}
	defer leave()
	who, _, err := h.whose(engine, account)
	if err != nil {
		return Account{}, h.failure(err, key{engine: engine})
	}
	if none := session.NoSignIn(engine); none != nil {
		return h.account(who), h.failure(none, who)
	}
	limited, cancel := context.WithTimeout(ctx, signInWait)
	defer cancel()
	if err := h.signInApart(limited, who); err != nil {
		switch {
		case h.life.Err() != nil:
			return Account{}, closing()
		case ctx.Err() != nil:
			return h.account(who), &Failure{Text: "You stopped the sign-in."}
		case limited.Err() != nil:
			return h.account(who), &Failure{Text: "The sign-in was not finished in time."}
		}
		return h.account(who), h.failure(err, who)
	}
	return h.account(who), nil
}

func (h *Head) signInApart(ctx context.Context, who key) error {
	one, err := h.apart(ctx, who, true)
	if err != nil {
		return err
	}
	defer func() { _ = one.end() }()
	if err := one.talk.SignIn(ctx); err != nil {
		return err
	}
	// The models and modes of who was signed in before do not count any more.
	h.mu.Lock()
	book := h.book
	h.factsOf(who).forgetLimits()
	delete(h.modes, who)
	h.mu.Unlock()
	if book != nil {
		book.Forget(who.String())
	}
	h.learn(ctx, one)
	return nil
}
