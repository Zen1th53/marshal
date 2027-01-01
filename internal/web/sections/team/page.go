package team

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
)

type fields = map[string]any

// Page keeps how the engines stand.
type Page struct {
	needs   Needs
	ctx     context.Context
	changed func()
	running sync.WaitGroup
	changes func()

	mu      sync.Mutex
	engines []Engine
	looking bool
	again   bool // another look was asked for meanwhile
	trouble string
	busy    map[string]*busy
	signed  map[account]Signing
}

// account is one account of an engine; an empty id is the usual one.
type account struct{ engine, id string }

// Signing is how a sign-in stands that was begun from a reply. State is "running",
// "done", "failed" or empty, Since when it came to that.
type Signing struct {
	State, Why string
	Since      time.Time
}

// Signing tells that of one account, and whether one can be begun at all.
func (p *Page) Signing(engine, id string) (s Signing, offered bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.signed[account{engine, id}], p.needs.SignInTo != nil
}

// signTo signs in to one account and keeps how that goes.
func (p *Page) signTo(engine, id string) any {
	who := account{engine, id}
	stands := func(s Signing) {
		s.Since = time.Now()
		p.mu.Lock()
		p.signed[who] = s
		p.mu.Unlock()
	}
	return p.begin(engine, "signin", func(ctx context.Context) error {
		stands(Signing{State: "running"})
		p.changed()
		err := p.needs.SignInTo(ctx, engine, id)
		switch {
		case ctx.Err() != nil:
			stands(Signing{})
		case err != nil:
			stands(Signing{State: "failed", Why: line(err)})
		default:
			stands(Signing{State: "done"})
		}
		return err
	})
}

// busy is what is being done with one engine.
type busy struct {
	signing  bool
	progress string
	cancel   context.CancelFunc
}

// New makes the page.
func New(needs Needs) *Page {
	return &Page{needs: needs, changed: func() {}, changes: func() {}, busy: map[string]*busy{}, signed: map[account]Signing{}}
}

// AfterChange is called when a user has signed in to an engine.
func (p *Page) AfterChange(call func()) { p.changes = call }

// Begin looks at the engines once.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	p.Again()
	if p.needs.Changed == nil {
		return
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		for told := p.needs.Changed(ctx); ; {
			select {
			case <-ctx.Done():
				return
			case _, more := <-told:
				if !more {
					return
				}
			}
			p.Again()
			if p.changes != nil {
				p.changes()
			}
		}
	}()
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

// Again looks at the engines once more, beside the page. A look that is asked for
// during another one follows it.
func (p *Page) Again() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.needs.Engines == nil || p.ctx.Err() != nil {
		return
	}
	if p.looking {
		p.again = true
		return
	}
	p.looking = true
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		for more := true; more; {
			engines, err := p.needs.Engines(p.ctx)
			p.mu.Lock()
			more = p.again && p.ctx.Err() == nil
			p.again, p.looking, p.trouble = false, more, ""
			if err != nil {
				p.trouble = line(err)
			}
			for _, e := range engines {
				p.keep(e)
			}
			p.mu.Unlock()
			p.changed()
		}
	}()
}

func line(err error) string { return strings.ReplaceAll(err.Error(), "\n", " ") }

// keep needs mu.
func (p *Page) keep(e Engine) {
	if e.Checked.IsZero() {
		e.Checked = time.Now()
	}
	at := slices.IndexFunc(p.engines, func(b Engine) bool { return b.ID == e.ID })
	if at < 0 {
		p.engines = append(p.engines, e)
		return
	}
	p.engines[at] = e
}

// Workers are the engines in the form the pages draw. left is the least
// percentage that an engine has left, or -1.
func (p *Page) Workers(left func(engine string) int) []any {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []any{}
	for _, e := range p.engines {
		facts := fields{"installation": map[Known]string{Yes: "installed", No: "not installed"}[e.Installed], "version": e.Version, "adapter": e.Adapter,
			"signIn": map[Known]string{Yes: "signed in", No: "not signed in", Unknown: "unknown"}[e.SignedIn], "account": e.Account,
			"verifiedAt": e.Checked.UTC().Format(time.RFC3339)}
		b := p.busy[e.ID]
		one := fields{"provider": e.ID, "signedIn": e.SignedIn == Yes, "reason": e.Why, "leftPct": left(e.ID), "facts": facts,
			"ways": append([]Way{}, e.Ways...), "button": e.Button, "checking": b != nil && !b.signing, "signing": b != nil && b.signing}
		if e.Installed == No && e.Install != nil {
			one["canInstall"] = true
		}
		if b != nil && b.progress != "" {
			one["reason"] = b.progress
		}
		if e.Installed != Unknown {
			one["installed"] = e.Installed == Yes
		}
		out = append(out, one)
	}
	return out
}

// Frame says what can be pressed.
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return fields{"ready": p.needs.Engines != nil, "looking": p.looking, "trouble": p.trouble,
		"can": fields{"check": p.needs.Check != nil, "signin": p.needs.SignIn != nil, "skills": p.needs.Skills != nil}}
}

// Read lists the skills of the engines.
func (p *Page) Read(ask func(string) string) any {
	if ask("what") != "skills" || p.needs.Skills == nil {
		return refused("This is not offered here.")
	}
	return fields{"status": "done", "skills": append([]Skill{}, p.needs.Skills()...)}
}

// Do carries out one press.
func (p *Page) Do(action string, body json.RawMessage) any {
	var q struct{ Engine, Way, Account string }
	if json.Unmarshal(body, &q) != nil {
		return refused("The request could not be read.")
	}
	p.mu.Lock()
	at := slices.IndexFunc(p.engines, func(e Engine) bool { return e.ID == q.Engine })
	b := p.busy[q.Engine]
	known := at >= 0
	var install func(context.Context, func(string)) error
	if known && p.engines[at].Installed == No {
		install = p.engines[at].Install
	}
	ways := known && slices.ContainsFunc(p.engines[at].Ways, func(w Way) bool { return w.ID == q.Way })
	p.mu.Unlock()
	switch {
	case action == "install" && install != nil:
		return p.begin(q.Engine, action, func(ctx context.Context) error {
			return install(ctx, func(line string) {
				p.mu.Lock()
				p.busy[q.Engine].progress = line
				p.mu.Unlock()
				p.changed()
			})
		})
	case action == "check" && p.needs.Check != nil && known:
		return p.begin(q.Engine, action, func(context.Context) error { return nil })
	case action == "signin" && p.needs.SignIn != nil && ways:
		return p.begin(q.Engine, action, func(ctx context.Context) error { return p.needs.SignIn(ctx, q.Engine, q.Way) })
	case action == "signinto" && p.needs.SignInTo != nil && q.Engine != "":
		return p.signTo(q.Engine, q.Account)
	case action == "stop" && b != nil:
		b.cancel()
		return fields{"status": "done"}
	}
	return refused("This is not offered here.")
}

// begin does one thing with an engine beside the page and looks at it afterwards.
func (p *Page) begin(engine, action string, do func(context.Context) error) any {
	ctx, cancel := context.WithCancel(p.ctx)
	p.mu.Lock()
	if p.busy[engine] != nil || p.ctx.Err() != nil {
		p.mu.Unlock()
		cancel()
		return refused("This is being done already.")
	}
	p.busy[engine] = &busy{signing: action == "signin", cancel: cancel}
	p.running.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.running.Done()
		defer cancel()
		failed := do(ctx)
		stopped := ctx.Err() != nil
		var now Engine
		err := failed
		looked := !stopped && p.needs.Check != nil && (action != "install" || failed == nil)
		if looked {
			now, err = p.needs.Check(ctx, engine)
		}
		p.mu.Lock()
		delete(p.busy, engine)
		if looked && (err == nil || action == "install" && now.Installed == Yes) {
			now.ID = engine
			p.keep(now)
		}
		why := failed
		if why == nil {
			why = err
		}
		if at := slices.IndexFunc(p.engines, func(e Engine) bool { return e.ID == engine }); at >= 0 && why != nil && !stopped {
			p.engines[at].Why = line(why)
		}
		p.mu.Unlock()
		p.changed()
		if action != "check" && failed == nil && !stopped {
			p.changes()
			if !looked {
				p.Again()
			}
		}
	}()
	p.changed()
	return fields{"status": "done"}
}

func refused(text string) any { return fields{"status": "refused", "text": text} }
