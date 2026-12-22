package decide

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

func ready(id string, left int) Provider {
	return Provider{ID: id, Enabled: true, Installed: read(true), SignedIn: read(true), Paused: read(false), Room: read(true), Left: read(left)}
}

// but returns a provider with one fact changed.
func but(p Provider, change func(*Provider)) Provider {
	change(&p)
	return p
}

func TestFailoverOrder(t *testing.T) {
	unknownLimit := func(p *Provider) { p.Room, p.Left = Reading[bool]{}, Reading[int]{} }
	for name, c := range map[string]struct {
		inUse     string
		providers []Provider
		want, why string
		rejected  string
	}{
		"most left first": {"codex,claude,agy", []Provider{ready("codex", 20), ready("claude", 50), ready("agy", 80)},
			"agy,claude,codex", "agy takes over first: 80% of its limit is left", ""},
		"order in use settles ties": {"claude,codex,agy", []Provider{ready("agy", 40), ready("codex", 40), ready("claude", 40)},
			"claude,codex,agy", "40%", ""},
		"unknown limit after a known one": {"codex,claude", []Provider{but(ready("codex", 0), unknownLimit), ready("claude", 3)},
			"claude,codex", "3%", ""},
		"stale limit counts as unknown": {"codex,claude", []Provider{but(ready("codex", 0), func(p *Provider) { p.Left = stale(90) }), ready("claude", 3)},
			"claude,codex", "3%", ""},
		"no limit known": {"codex,claude", []Provider{but(ready("codex", 0), unknownLimit), but(ready("claude", 0), unknownLimit)},
			"codex,claude", "the order in use decides", ""},
		"one ready": {"codex,claude", []Provider{ready("codex", 0), ready("claude", 5)},
			"claude", "no other provider in the order is ready", "codex:no-room"},
		"never adds a provider": {"codex", []Provider{ready("codex", 5), ready("agy", 99)}, "codex", "", ""},
		"spaces and repeats":    {" codex , claude,codex,", []Provider{ready("codex", 9), ready("claude", 5)}, "codex,claude", "", ""},
		"each reason": {"a,b,c,d,e,f,g,h", []Provider{
			but(ready("a", 9), func(p *Provider) { p.Enabled = false }),
			but(ready("b", 9), func(p *Provider) { p.Installed = Reading[bool]{} }),
			but(ready("c", 9), func(p *Provider) { p.Installed = read(false) }),
			but(ready("d", 9), func(p *Provider) { p.SignedIn = stale(true) }),
			but(ready("e", 9), func(p *Provider) { p.SignedIn = read(false) }),
			but(ready("f", 9), func(p *Provider) { p.Room = read(false) }),
			ready("h", 9)},
			"h", "", "a:disabled b:install-unknown c:not-installed d:sign-in-unknown e:signed-out f:no-room g:not-checked"},
		// A pause after failures is not a usage limit, and is not called one.
		"paused": {"codex,claude,agy", []Provider{
			but(ready("codex", 90), func(p *Provider) { p.Paused = read(true) }),
			but(ready("claude", 20), func(p *Provider) { p.Paused = Reading[bool]{} }), ready("agy", 10)},
			"claude,agy", "20%", "codex:paused"},
		"nobody": {"codex", []Provider{ready("codex", 0)}, "", "No provider", "codex:no-room"},
		"a past reset is not room": {"codex", []Provider{but(ready("codex", 0), func(p *Provider) { p.ResetsAt = read(now.Add(-time.Hour)) })},
			"", "No provider", "codex:no-room"},
		"all switched off": {"none", nil, "", "switched on", ""},
		"no order":         {"", nil, "", "could not be read", ""},
	} {
		t.Run(name, func(t *testing.T) {
			d := FailoverOrder(automatic("failover-order", c.inUse), c.providers)
			check(t, d, c.want, c.why)
			var rejected []string
			for _, r := range d.Rejected {
				rejected = append(rejected, r.Value.Text+":"+r.Reason)
			}
			if got := strings.Join(rejected, " "); got != c.rejected {
				t.Errorf("rejected %q, want %q", got, c.rejected)
			}
		})
	}
}

func TestFailoverOrderIsSteady(t *testing.T) {
	s := automatic("failover-order", "codex,claude,agy")
	s.Previous = FailoverOrder(s, []Provider{ready("codex", 60), ready("claude", 50), ready("agy", 40)})
	check(t, s.Previous, "codex,claude,agy", "")
	for name, c := range map[string]struct {
		codex, claude, agy int
		want, why          string
	}{
		"a little more":              {51, 60, 45, "codex,claude,agy", "it did last time"},
		"clearly more":               {50, 60, 45, "claude,codex,agy", "60%"},
		"clearly more further down":  {60, 30, 40, "codex,agy,claude", "60%"},
		"small steps that add up":    {55, 50, 65, "agy,codex,claude", "65%"},
		"a provider without room":    {59, 0, 60, "agy,codex", "60%"},
		"everyone went down equally": {10, 9, 8, "codex,claude,agy", "10%"},
	} {
		t.Run(name, func(t *testing.T) {
			check(t, FailoverOrder(s, []Provider{ready("codex", c.codex), ready("claude", c.claude), ready("agy", c.agy)}), c.want, c.why)
		})
	}
	lost := but(ready("codex", 60), func(p *Provider) { p.Left = Reading[int]{} })
	check(t, FailoverOrder(s, []Provider{lost, ready("claude", 5), ready("agy", 4)}), "claude,agy,codex", "5%")
	// A new order from the owner starts afresh.
	s.Record.Effective = value("agy,claude,codex")
	check(t, FailoverOrder(s, []Provider{ready("codex", 40), ready("claude", 40), ready("agy", 40)}), "agy,claude,codex", "40%")
}

func TestFailoverOrderOfTheOwnerStays(t *testing.T) {
	s := automatic("failover-order", "codex,claude")
	s.Record.Pin = "project-setting"
	d := FailoverOrder(s, []Provider{ready("codex", 5), ready("claude", 50)})
	check(t, d, "claude,codex", "The owner's own value stays.")
	if d.Effective != value("codex,claude") || d.Effect != settingscatalog.EffectIncomparable {
		t.Errorf("record %+v", d)
	}
}

func allProviders(left int) []Provider {
	var out []Provider
	for i, id := range marshal.DefaultProviderOrder() {
		p := ready(id, left+i)
		p.ResetsAt = read(now.Add(time.Hour))
		out = append(out, p)
	}
	return out
}

func TestFailoverOrderInTheLog(t *testing.T) {
	log := openLog(t)
	s := registered(t, "failover-order", marshal.DefaultSettings())
	first := FailoverOrder(s, allProviders(50))
	recorded(t, log, first, true)
	if settingscatalog.EditionLabel == "governed" {
		check(t, first, "", "edition fixes")
		return
	}
	if got := strings.Split(first.Proposed.Text, ","); len(got) != len(allProviders(0)) {
		t.Fatalf("the order in use %q was not read: %+v", s.Record.Effective.Text, first)
	}
	s.Previous = first
	for left := 49; left > 0; left-- {
		recorded(t, log, FailoverOrder(s, allProviders(left)), false)
	}
	recorded(t, log, FailoverOrder(s, nil), true)
	if a, b := FailoverOrder(s, allProviders(50)), FailoverOrder(s, allProviders(50)); !reflect.DeepEqual(a, b) {
		t.Errorf("%+v and %+v", a, b)
	}
	var none store.SettingDecision
	if s.Previous = none; FailoverOrder(s, allProviders(50)).Proposed.State != store.SettingValueSet {
		t.Error("the first choice needs no earlier one")
	}
}
