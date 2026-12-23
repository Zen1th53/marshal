package acp

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

// This file reads what an agent says about the owner's account: its limits, its
// name, its plan and whether it is signed in. All of it belongs to the
// connection and not to one session, and it can come at any time.

// maxMeters bounds the limits that are kept of one account.
const maxMeters = 32

// Limits is how the limits that an agent reports become Marshal's own. The
// protocol groups them in pools with meters. A meter without a percentage or a
// reset is left out, because nobody can tell how long it holds.
type Limits struct {
	// Main is the pool that limits every model. The windows of another pool
	// carry its name as their LimitID.
	Main string
	// From says where the figures come from, in words for the owner.
	From string
	// Window, when set, can change what became of a meter, or leave it out with
	// false. The agent's own texts are never used for a label.
	Window func(pool, meter string, w usage.Window) (usage.Window, bool)
	// Changed, when set, gets the limits each time the agent reports them. It
	// must return at once: the agent is not read meanwhile.
	Changed func(usage.Quota)
}

// accountLimits is the newest report. Session.mu guards it.
type accountLimits struct {
	reported bool
	asking   bool
	at       time.Time
	meters   []meterWindow
	refused  []meterWindow // what a refusal proved, until its reset or a turn that ends well
}

type meterWindow struct {
	pool, meter string
	usage.Window
}

func (m meterWindow) same(o meterWindow) bool { return m.pool == o.pool && m.meter == o.meter }

type quotaMeter struct {
	ID       string    `json:"meterId"`
	Used     *float64  `json:"usedPercent"`
	Window   string    `json:"window"`
	ResetsAt time.Time `json:"resetsAt"`
	Status   string    `json:"status"`
}

// Limits returns what the agent has reported by itself. It asks for nothing that
// has to be waited for: before the first report the limits are unknown.
func (s *Session) Limits(ctx context.Context) (usage.Quota, error) {
	if err := ctx.Err(); err != nil {
		return usage.Quota{}, chattransport.Refuse(err)
	}
	s.mu.Lock()
	if !s.caps.Limits {
		s.mu.Unlock()
		return usage.Quota{}, s.unsupported("reading limits from the session")
	}
	g, err := s.usableLocked()
	if err != nil {
		s.mu.Unlock()
		return usage.Quota{}, err
	}
	quota, reported := g.quotaLocked(time.Now()), g.limits.reported
	s.mu.Unlock()
	if !reported {
		g.askLimits()
	}
	return quota, nil
}

// askLimits asks for the limits once at a time and does not wait for them.
func (g *generation) askLimits() {
	s := g.s
	s.mu.Lock()
	asking := g.limits.asking
	g.limits.asking = true
	s.mu.Unlock()
	if asking {
		return
	}
	go func() {
		over := func() {
			s.mu.Lock()
			g.limits.asking = false
			s.mu.Unlock()
		}
		err := g.client.start(s.life, "quota/status", map[string]any{}, nil, func(raw json.RawMessage, err error) {
			over()
			if err == nil {
				g.limitsSaid(raw)
			}
		})
		if err != nil {
			over()
		}
	}()
}

// limitsSaid takes a report. It is always the whole, so what it leaves out is
// gone, also after a change of the account.
func (g *generation) limitsSaid(raw json.RawMessage) {
	limits := g.s.options.Limits
	if limits == nil {
		return
	}
	var in struct {
		Pools *[]struct {
			ID     string            `json:"poolId"`
			Meters []json.RawMessage `json:"meters"`
		} `json:"pools"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Pools == nil {
		return
	}
	now := time.Now()
	var meters []meterWindow
	for _, pool := range *in.Pools {
		for _, one := range pool.Meters {
			var meter quotaMeter
			if len(meters) == maxMeters || json.Unmarshal(one, &meter) != nil {
				continue // one that cannot be read does not harm the others
			}
			if w, ok := limits.window(pool.ID, meter, now); ok {
				meters = append(meters, w)
			}
		}
	}
	s := g.s
	s.mu.Lock()
	g.limits.reported, g.limits.at, g.limits.meters = true, now, meters
	if len(*in.Pools) == 0 {
		g.limits.refused = nil
	}
	quota := g.quotaLocked(now)
	s.mu.Unlock()
	if limits.Changed != nil {
		limits.Changed(quota)
	}
}

func (l *Limits) window(pool string, m quotaMeter, now time.Time) (meterWindow, bool) {
	spent := m.Status == "exceeded"
	switch {
	case pool == "" || m.ID == "" || m.ResetsAt.IsZero():
		return meterWindow{}, false
	case !spent && (m.Used == nil || math.IsNaN(*m.Used) || *m.Used < 0):
		return meterWindow{}, false
	}
	w := usage.Window{ResetsAt: m.ResetsAt, Duration: isoDuration(m.Window), ObservedAt: now, From: l.From, LimitID: chattransport.OneLine(pool, 80)}
	if pool == l.Main {
		w.LimitID = ""
	}
	if !spent {
		w.LeftPercent = 100 - min(100, *m.Used)
	}
	// A label with a space would read as the name of a family of models.
	w.Label = strings.ReplaceAll(chattransport.OneLine(m.ID, 40), " ", "-")
	if minutes := int64(w.Duration / time.Minute); minutes > 0 {
		w.Label = usage.HumaneWindow(strconv.FormatInt(minutes, 10) + "m")
	}
	if l.Window != nil {
		var ok bool
		if w, ok = l.Window(pool, m.ID, w); !ok {
			return meterWindow{}, false
		}
	}
	return meterWindow{pool, m.ID, w}, true
}

var rxISODuration = regexp.MustCompile(`^P(?:(\d{1,4})W)?(?:(\d{1,4})D)?(?:T(?:(\d{1,5})H)?(?:(\d{1,6})M)?)?$`)

// isoDuration reads a length in weeks, days, hours and minutes. Months have no
// fixed length, so they stay unknown.
func isoDuration(text string) (length time.Duration) {
	found := rxISODuration.FindStringSubmatch(text)
	if found == nil {
		return 0
	}
	for i, unit := range []time.Duration{7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute} {
		n, _ := strconv.Atoi(found[i+1])
		length += time.Duration(n) * unit
	}
	return length
}

// limitRefused takes in what a refusal says about the limit behind it. It is
// proof that this limit is used up for the model that runs, whatever the last
// report said. Without a reset it proves nothing that could be waited for.
func (g *generation) limitRefused(data json.RawMessage) {
	var in struct {
		Pool     string    `json:"poolId"`
		Meter    string    `json:"meterId"`
		ResetsAt time.Time `json:"resetsAt"`
	}
	if absent(data) || json.Unmarshal(data, &in) != nil {
		return
	}
	now := time.Now()
	limits := g.s.options.Limits
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	meter := quotaMeter{ID: in.Meter, ResetsAt: in.ResetsAt, Status: "exceeded"}
	for _, m := range g.limits.meters {
		if m.pool == in.Pool && m.meter == in.Meter && m.Duration > 0 {
			meter.Window = "PT" + strconv.FormatInt(int64(m.Duration/time.Minute), 10) + "M"
		}
	}
	w, ok := limits.window(in.Pool, meter, now)
	if !ok {
		return
	}
	if w.LimitID != "" && w.LimitModel == "" {
		w.LimitModel = g.known.facts.Model.Current
	}
	g.limits.refused = slices.DeleteFunc(g.limits.refused, w.same)
	if len(g.limits.refused) < maxMeters {
		g.limits.refused = append(g.limits.refused, w)
	}
}

// limitOver forgets what refusals proved, because the agent has answered again.
func (g *generation) limitOver() {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	g.limits.refused = nil
}

func (g *generation) quotaLocked(now time.Time) usage.Quota {
	o, l := g.s.options, &g.limits
	q := usage.Quota{Provider: o.Provider, ReadAt: now, Reason: usage.ReasonNotReported, Plan: g.known.facts.Plan}
	if strings.Contains(g.known.facts.Account, "@") {
		q.Email = g.known.facts.Account
	}
	add := func(m meterWindow) {
		q.Windows = append(q.Windows, m.At(now))
		if m.ObservedAt.After(q.AsOf) {
			q.AsOf = m.ObservedAt
		}
	}
	l.refused = slices.DeleteFunc(l.refused, func(m meterWindow) bool { return m.ResetPassed(now) })
	for _, m := range l.meters {
		if !slices.ContainsFunc(l.refused, m.same) {
			add(m)
		}
	}
	for _, m := range l.refused {
		add(m)
	}
	if len(q.Windows) > 0 {
		q.Known, q.Reason, q.From = true, "", o.Limits.From
		q.Stale = now.Sub(q.AsOf) >= usage.FreshFor
	}
	return q
}

// accountSaid reads the account in the protocol's own words.
func (g *generation) accountSaid(raw json.RawMessage) {
	var in struct {
		State    string `json:"state"`
		Accounts []struct {
			Label  string `json:"label"`
			Email  string `json:"email"`
			Active bool   `json:"active"`
		} `json:"accounts"`
	}
	if !g.s.options.ReadsAccount || json.Unmarshal(raw, &in) != nil || in.State == "" {
		return
	}
	signIn := map[string]chattransport.SignInState{"authenticated": chattransport.SignedIn, "unauthenticated": chattransport.SignedOut}[in.State]
	name := ""
	for _, a := range in.Accounts {
		if a.Active || len(in.Accounts) == 1 {
			name = accountName(a.Email, a.Label)
			break
		}
	}
	g.note(false, func(k *known) {
		k.stateKnown = true
		k.setAccount(signIn, name, "")
	})
}

// identitySaid reads the older notification, which alone names the plan. What it
// says of the sign-in counts only until the protocol's own words are there: "no
// account" can also mean that none is needed.
func (g *generation) identitySaid(raw json.RawMessage) {
	var in struct {
		Status struct {
			Kind    string `json:"kind"`
			Label   string `json:"label"`
			Account struct {
				Email string `json:"email"`
				Plan  string `json:"plan"`
			} `json:"account"`
		} `json:"authStatus"`
	}
	if !g.s.options.ReadsAccount || json.Unmarshal(raw, &in) != nil || in.Status.Kind == "" {
		return
	}
	who := in.Status
	name, signIn := accountName(who.Account.Email, who.Label), chattransport.SignedIn
	if who.Kind == "none" {
		name, signIn = "", chattransport.SignedOut
	}
	g.note(false, func(k *known) {
		if k.stateKnown {
			signIn = k.signIn
		}
		k.setAccount(signIn, name, usage.PlanLabel(g.s.options.Provider, who.Account.Plan))
	})
}

// setAccount keeps the plan only as long as the account is the same.
func (k *known) setAccount(signIn chattransport.SignInState, name, plan string) {
	if plan == "" && name == k.facts.Account {
		plan = k.facts.Plan
	}
	k.signIn, k.facts.SignIn, k.facts.Account, k.facts.Plan = signIn, signIn, name, plan
}

// accountName is a name of the account that does not give the address away.
func accountName(email, label string) string {
	if masked := usage.MaskEmail(email); masked != "" {
		return masked
	}
	if strings.Contains(label, "@") {
		return ""
	}
	return chattransport.OneLine(label, maxName)
}
