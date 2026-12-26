package limits

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

const freshFor = 30 * time.Minute // after that a reading is called old

type fields = map[string]any

// Page keeps what was read last. An engine that is not in a later answer keeps
// its last reading, with its age.
type Page struct {
	needs   Needs
	ctx     context.Context
	changed func()
	running sync.WaitGroup

	mu             sync.Mutex
	selected       bool
	engine, model  string
	accounts       []Account
	reading, again bool
	trouble        string
	reached        map[string]time.Time // by engine, when it said that a limit is reached
}

// New makes the page.
func New(needs Needs) *Page {
	return &Page{needs: needs, changed: func() {}, reached: map[string]time.Time{}}
}

// Begin reads the limits once.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	if p.needs.LimitsFor == nil {
		p.Again()
	}
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

// Reached reads the limits again because an engine says that one is reached. What was read
// of its account before is old from now on.
func (p *Page) Reached(engine string) {
	p.mu.Lock()
	p.reached[engine] = time.Now()
	p.mu.Unlock()
	p.Again()
}

// old reports whether the figures of an account do not hold any more. It needs mu.
func (p *Page) old(a Account, now time.Time) bool {
	if now.Sub(a.Read) >= freshFor {
		return true
	}
	if !a.Read.Before(p.reached[a.Engine]) || slices.ContainsFunc(a.Spans, func(s Span) bool { return s.left() == 0 }) {
		return false // figures that show the limit were read at it
	}
	used, there := p.inUse(a.Engine)
	return there && used.Name == a.Name
}

// For refreshes the reading when a frame shows a different model.
func (p *Page) For(engine, model string) {
	if p.needs.LimitsFor == nil {
		return
	}
	p.mu.Lock()
	if p.selected && p.engine == engine && p.model == model {
		p.mu.Unlock()
		return
	}
	p.selected = true
	p.engine, p.model = engine, model
	p.accounts = nil
	p.mu.Unlock()
	p.Again()
}

func (p *Page) ready() bool { return p.needs.Limits != nil || p.needs.LimitsFor != nil }

// Again reads the limits beside the page, once at a time.
func (p *Page) Again() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.ready() || p.ctx.Err() != nil {
		return
	}
	if p.reading {
		p.again = true
		return
	}
	p.reading = true
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		for more := true; more; {
			p.mu.Lock()
			engine, model := p.engine, p.model
			p.mu.Unlock()
			var accounts []Account
			var err error
			if read := p.needs.LimitsFor; read != nil {
				accounts, err = read(p.ctx, engine, model)
			} else {
				accounts, err = p.needs.Limits(p.ctx)
			}
			p.mu.Lock()
			if engine == p.engine && model == p.model {
				p.take(accounts, err, time.Now())
			}
			more = p.again && p.ctx.Err() == nil
			p.again, p.reading = false, more
			p.mu.Unlock()
			p.changed()
		}
	}()
	go p.changed()
}

// take needs mu.
func (p *Page) take(accounts []Account, err error, now time.Time) {
	p.trouble = ""
	if err != nil {
		p.trouble = strings.ReplaceAll(err.Error(), "\n", " ")
	}
	if err == nil {
		// An account that an engine does not name any more is gone, or has another
		// name now, such as its address after the sign-in was read.
		p.accounts = slices.DeleteFunc(p.accounts, func(old Account) bool {
			of := func(a Account) bool { return a.Engine == old.Engine }
			same := func(a Account) bool { return of(a) && a.Name == old.Name }
			return slices.ContainsFunc(accounts, of) && !slices.ContainsFunc(accounts, same)
		})
	}
	for _, a := range accounts {
		if a.Read.IsZero() {
			a.Read = now
		}
		at := slices.IndexFunc(p.accounts, func(b Account) bool { return b.Engine == a.Engine && b.Name == a.Name })
		switch {
		case at < 0:
			p.accounts = append(p.accounts, a)
		case len(a.Spans) == 0 && a.Why != "":
			// It could not be read now: the last figures stay, with their age.
			p.accounts[at].Why = a.Why
		default:
			p.accounts[at] = a
		}
	}
}

// span names the two usual windows as the page knows them.
func (s Span) label() string {
	name := strings.ToLower(s.Name)
	switch {
	case s.Length == 5*time.Hour, s.Length == 0 && strings.HasPrefix(name, "5h"):
		return "5h"
	case s.Length == 7*24*time.Hour, s.Length == 0 && strings.HasPrefix(name, "week"):
		return "weekly"
	}
	return s.Name
}

// missing are the usual windows that Claude did not tell: it always has both, but
// leaves one out while nothing of it is used or right after its reset.
func (a Account) missing() (labels []string) {
	if a.Engine != "claude" || len(a.Spans) == 0 {
		return nil
	}
	for _, label := range []string{"5h", "weekly"} {
		if !slices.ContainsFunc(a.Spans, func(s Span) bool { return s.Model == "" && s.label() == label }) {
			labels = append(labels, label)
		}
	}
	return labels
}

func (s Span) left() float64 { return min(max(100-s.Used, 0), 100) }

// state is whether the account has room, and when it has room again.
func (a Account) state(now time.Time) fields {
	room := fields{"state": "room", "name": a.Name}
	var back time.Time
	known, out := false, false
	for _, s := range a.Spans {
		if s.Model != "" || !s.Resets.IsZero() && !s.Resets.After(now) {
			continue
		}
		known = true
		if s.left() == 0 {
			out = true
			if s.Resets.After(back) {
				back = s.Resets
			}
		}
	}
	if !known {
		return fields{"state": "unknown", "name": a.Name}
	}
	if out {
		room["state"] = "limited"
		if !back.IsZero() {
			room["returnsAt"] = back.UTC().Format(time.RFC3339)
		}
	}
	return room
}

// Accounts are the readings in the form the page draws.
func (p *Page) Accounts(now time.Time) []any {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []any{}
	for _, a := range p.accounts {
		read := a.Read.UTC().Format(time.RFC3339)
		one := fields{"provider": a.Engine, "plan": a.Plan, "dispatch": a.InUse, "asOf": read, "readAt": read,
			"freshForSec": int(freshFor.Seconds()), "from": a.Source, "room": a.state(now)}
		if strings.Contains(a.Name, "@") {
			one["email"] = a.Name
		} else {
			one["label"] = a.Name
		}
		if a.Why != "" {
			one["err"] = a.Why
		}
		if p.old(a, now) {
			one["stale"] = true
			if room := one["room"].(fields); room["state"] == "room" {
				room["state"] = "unknown"
			}
		}
		tight, rows := -1, []fields{}
		for i, s := range a.Spans {
			if s.Model == "" && (tight < 0 || s.left() < a.Spans[tight].left()) {
				tight = i
			}
		}
		for i, s := range a.Spans {
			row := fields{"label": s.label(), "percentLeft": s.left(), "source": a.Source, "drives": i == tight}
			if s.Model != "" {
				if strings.Contains(s.Name, s.Model) {
					row["label"] = s.Name // it names the model itself
				}
				row["family"], row["otherModel"] = s.Model, true
			}
			if !s.Resets.IsZero() {
				row["resetsAt"] = s.Resets.UTC().Format(time.RFC3339)
			}
			rows = append(rows, row)
		}
		one["rows"] = rows
		if gone := a.missing(); len(gone) > 0 {
			one["untold"] = gone
		}
		out = append(out, one)
	}
	return out
}

// Line is what the status line says of an engine's limits; nil when nothing is
// known. It is the account in use, or the only one.
func (p *Page) Line(engine string, now time.Time) any {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, there := p.inUse(engine)
	if !there {
		return nil
	}
	out, full, brief := fields{"stale": a.Why != "" || p.old(a, now)}, []string{}, []string{}
	most, tight := -1.0, ""
	for _, name := range []struct{ label, short, reset string }{{"5h", "5h", "reset5h"}, {"weekly", "wk", "resetWk"}} {
		i := slices.IndexFunc(a.Spans, func(s Span) bool { return s.label() == name.label && s.Model == "" })
		if i < 0 {
			continue
		}
		s := a.Spans[i]
		text := fmt.Sprintf("%s %d%% used", name.short, int(math.Floor(100-s.left())))
		brief = append(brief, text)
		if s.Used > most {
			most, tight = s.Used, text
		}
		if !s.Resets.IsZero() {
			out[name.reset] = s.Resets.UTC().Format(time.RFC3339)
			text += " (" + until(s.Resets, now) + ")"
		}
		full = append(full, text)
	}
	if len(full) == 0 {
		// An engine with other windows: the one with the least left, by its own name.
		i := -1
		for at, s := range a.Spans {
			if s.Model == "" && strings.TrimSpace(s.Name) != "" && (i < 0 || s.Used > a.Spans[i].Used) {
				i = at
			}
		}
		if i < 0 {
			return nil
		}
		s := a.Spans[i]
		tight = fmt.Sprintf("%s %d%% used", s.Name, int(math.Floor(100-s.left())))
		full, brief, out["name"] = []string{tight}, []string{tight}, s.Name
		if !s.Resets.IsZero() {
			out["reset5h"] = s.Resets.UTC().Format(time.RFC3339)
			full[0] += " (" + until(s.Resets, now) + ")"
		}
	}
	out["full"], out["medium"], out["short"] = strings.Join(full, " · "), strings.Join(brief, " · "), tight
	return out
}

// Resets is when the first limit of the engine comes back; nil when nobody told.
func (p *Page) Resets(engine string, now time.Time) any {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, there := p.inUse(engine)
	if !there {
		return nil
	}
	var first *Span
	for i, s := range a.Spans {
		if s.Model == "" && s.Resets.After(now) && (first == nil || s.Resets.Before(first.Resets)) {
			first = &a.Spans[i]
		}
	}
	if first == nil {
		return nil
	}
	in := until(first.Resets, now)
	return fields{"at": first.Resets.UTC().Format(time.RFC3339), "full": strings.TrimSpace(first.label() + " resets in " + in), "medium": "resets in " + in, "short": "in " + in}
}

// inUse is the account in use of an engine, or the only one. It needs mu.
func (p *Page) inUse(engine string) (Account, bool) {
	at := slices.IndexFunc(p.accounts, func(a Account) bool { return a.Engine == engine && a.InUse })
	if at < 0 {
		at = slices.IndexFunc(p.accounts, func(a Account) bool { return a.Engine == engine })
	}
	if at < 0 {
		return Account{}, false
	}
	return p.accounts[at], true
}

// until is a countdown as the status line moves it on: whole units, rounded down.
func until(end, now time.Time) string {
	left := end.Unix() - now.Unix()
	days, hours, minutes := left/86400, left%86400/3600, left%3600/60
	switch {
	case left <= 0:
		return "now"
	case days > 0 && hours > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh%02dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	case minutes > 0:
		return fmt.Sprintf("%dm", minutes)
	}
	return "<1m"
}

// Left is the least percentage that an engine has left; -1 is not known.
func (p *Page) Left(engine string, now time.Time) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	best := -1.0
	for _, a := range p.accounts {
		if a.Engine != engine || p.old(a, now) {
			continue
		}
		least := -1.0
		for _, s := range a.Spans {
			if s.Model == "" && (s.Resets.IsZero() || s.Resets.After(now)) && (least < 0 || s.left() < least) {
				least = s.left()
			}
		}
		best = max(best, least)
	}
	return int(math.Floor(best))
}

// Frame says whether the page is connected and what is being done.
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return fields{"ready": p.ready(), "reading": p.reading, "trouble": p.trouble}
}

// Read has nothing more to tell than the frame.
func (p *Page) Read(func(string) string) any { return nil }

// Do carries out the one press of the page.
func (p *Page) Do(action string, _ json.RawMessage) any {
	if action != "refresh" || !p.ready() {
		return fields{"status": "refused", "text": "This is not offered here."}
	}
	p.Again()
	return fields{"status": "done"}
}
