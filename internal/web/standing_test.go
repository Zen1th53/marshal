package web_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

func number(v float64) *float64 { return &v }

// standing is a window where the engines, their limits and this computer are told.
func standing(asked *atomic.Int32, signed chan string) web.Needs {
	needs := newOutside().needs()
	needs.Limits.Limits = func(context.Context) ([]web.Account, error) {
		n := asked.Add(1)
		back := time.Now().Add(2*time.Hour + 30*time.Second)
		return []web.Account{
			{Engine: "codex", Name: "abc…@example.org", Plan: "Plus", InUse: true, Source: "Codex", Spans: []web.LimitSpan{
				{Name: "5h limit", Used: 40 + float64(n), Length: 5 * time.Hour, Resets: back},
				{Name: "Weekly", Used: 88, Length: 7 * 24 * time.Hour, Resets: back.Add(48 * time.Hour)}}},
			{Engine: "claude", Spans: []web.LimitSpan{{Name: "5h limit", Used: 100, Length: 5 * time.Hour, Resets: back}}},
		}, nil
	}
	in := web.NotKnown
	needs.Team = web.TeamNeeds{
		Engines: func(context.Context) ([]web.TeamEngine, error) {
			return []web.TeamEngine{
				{ID: "codex", Installed: web.Yes, SignedIn: web.Yes, Version: "1.4", Adapter: "0.9"},
				{ID: "claude", Installed: web.Yes, SignedIn: web.Yes},
				{ID: "agy", Installed: web.Yes, SignedIn: web.No, Ways: []web.SignInWay{{ID: "google", Name: "Sign in with Google"}}}}, nil
		},
		Check: func(_ context.Context, engine string) (web.TeamEngine, error) {
			if engine == "codex" {
				return web.TeamEngine{}, errors.New("Codex does not start.")
			}
			return web.TeamEngine{ID: engine, Installed: web.Yes, SignedIn: in}, nil
		},
		SignIn: func(ctx context.Context, engine, way string) error {
			in = web.Yes
			select {
			case signed <- engine + " " + way:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	needs.Computer.Helpers = func() int { return 3 }
	needs.Computer.Read = func(context.Context) (web.Reading, error) {
		return web.Reading{Load: number(4.25), Threads: 16, Processor: number(31), Temperature: number(97), Hot: true, Source: "the system",
			Memory: &web.Space{Used: 32e9, Total: 64e9}, Disk: &web.Space{Used: 9e11, Total: 1e12}}, nil
	}
	return needs
}

func TestLimitsTeamAndComputer(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	signed := make(chan string)
	_, p := openWith(t, standing(&asked, signed))
	p.shows("limits.0.rows.0.percentLeft", 59)
	board := p.shows("limits.1.room.state", "limited")
	for path, want := range map[string]any{"limits.0.email": "abc…@example.org", "limits.0.rows.0.label": "5h", "limits.0.rows.1.drives": true,
		"limits.0.room.state": "room"} {
		if got := at(board, path); got != want {
			t.Errorf("%s is %v", path, got)
		}
	}
	// The answer of one press, and not one press more than was made.
	p.says(p.do("limits", "refresh", nil), "done")
	p.shows("limits.0.rows.0.percentLeft", 58)
	if n := asked.Load(); n != 2 {
		t.Errorf("the engines were asked %d times", n)
	}

	p.shows("workers.0.leftPct", 12)
	p.shows("workers.2.signedIn", false)
	p.says(p.do("team", "signin", fields{"engine": "agy", "way": "other"}), "refused")
	p.says(p.do("team", "signin", fields{"engine": "agy", "way": "google"}), "done")
	p.shows("workers.2.signing", true)
	p.says(p.do("team", "check", fields{"engine": "agy"}), "refused", "already")
	if got := <-signed; got != "agy google" {
		t.Errorf("signed in to %s", got)
	}
	p.shows("workers.2.signedIn", true)
	p.says(p.do("team", "check", fields{"engine": "codex"}), "done")
	p.shows("workers.0.reason", "Codex does not start.")

	// Nothing runs any more, so there is nothing to stop.
	p.says(p.do("team", "stop", fields{"engine": "agy"}), "refused")

	board = p.shows("system.tempC", 97)
	if at(board, "system.memPct") != float64(50) || at(board, "system.thermalGuard") != true {
		t.Errorf("the computer is %v", board["system"])
	}
	if now := p.json("GET", "/api/places/computer", nil); at(now, "cpuPct") != float64(31) {
		t.Errorf("the open page reads %v", now)
	}

	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	open := func(section string, words ...string) {
		t.Helper()
		b.run(`location.hash = "#console/` + section + `"; dispatchEvent(new Event("hashchange"))`)
		feed()
		feed()
		b.says(`document.body.querySelectorAll("#console-section, #console-health").filter(n => !n.hidden).map(n => n.textContent).join(" ")`, words...)
		b.calm()
	}
	open("host", "It runs hot", "31%", "97 °C", "32 of 64 GB")
	open("limits", "Claude is at its limit", "Codex runs low", "Full again in", "Plus plan", "abc…@example.org")
	before := asked.Load()
	b.run(`press(document.querySelector("#console-health"), "Refresh limits")`)
	for end := time.Now().Add(5 * time.Second); asked.Load() == before && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if asked.Load() != before+1 {
		t.Error("the press on Refresh limits went nowhere")
	}
	open("team", "Codex does not start.", "At its limit", "0 workers", "3 active helpers reported", "1-minute load 4.25 on 16 logical cores", "32 GB memory free", "100 GB free on the project drive")
	b.run(`press(document.querySelector("#console-section"), "Check it again: Claude")`)
	b.calm()
}

func TestSignInButtons(t *testing.T) {
	b := newBrowser(t)
	b.section("team", "console-team.js")
	b.run(`globalThis.draw = (w, can) => page.update({marshal: {provider: "claude"}, workers: [{provider: "agy", ...w}], places: {team: {can}}}, view);
	  draw({installed: true, signedIn: false, facts: {signIn: "not signed in"}, ways: [{id: "a", name: "Sign in with Google"}, {id: "b", name: "Use a key"}], button: {title: "", address: ""}}, {signin: true, check: true})`)
	b.says(`slot.textContent`, "Needs you to sign in", "Use a key")
	b.says(`slot.textContent`, "Nobody works right now.")
	b.run(`page.update({answering: true, marshal: {provider: "claude"}, workers: [{provider: "agy"}], places: {team: {}}}, view)`)
	if got := b.says(`slot.textContent`, "The Marshal is answering."); strings.Contains(got, "Nobody works") {
		t.Errorf("the page says %s", got)
	}
	b.run(`draw({installed: true, signedIn: false, ways: [{id: "a", name: "Sign in with Google"}, {id: "b", name: "Use a key"}]}, {signin: true, check: true})
	  press(slot, "Use a key: Antigravity")`)
	b.last(`"team","signin"`, `"engine":"agy"`, `"way":"b"`)
	b.run(`draw({installed: true, signing: true, signedIn: false, facts: {signIn: "not signed in"}}, {signin: true, check: true}); press(slot, "Stop the sign-in: Antigravity")`)
	b.last(`"team","stop"`)
	b.run(`draw({facts: {signIn: "unknown"}, button: {title: "Get it", address: "https://example.org/get"}}, {})`)
	b.says(`slot.textContent`, "Not checked yet", "Get it")
	b.run(`draw({installed: false, canInstall: true, button: {title: "Install Antigravity", address: "https://antigravity.google/download"}}, {check: true}); press(slot, "Install Antigravity")`)
	b.last(`"team","install"`, `"engine":"agy"`)
	b.run(`draw({installed: false, canInstall: true, checking: true, reason: "Installing Antigravity, 5 seconds so far."}, {check: true})`)
	b.says(`slot.textContent`, "Installing Antigravity, 5 seconds so far.")
	b.calm()
}

func TestInstallPress(t *testing.T) {
	needs := newOutside().needs()
	var count atomic.Int32
	var installed atomic.Bool
	needs.Install.FirstUse = func(context.Context) []web.Check {
		return []web.Check{{Name: "Codex", Ready: installed.Load()}}
	}
	resume := make(chan struct{})
	needs.Team = web.TeamNeeds{
		Engines: func(context.Context) ([]web.TeamEngine, error) {
			return []web.TeamEngine{{ID: "codex", Installed: web.No, Install: func(ctx context.Context, say func(string)) error {
				if count.Add(1) == 1 {
					return errors.New("Could not install Codex. Try again.")
				}
				say("Installing Codex…")
				select {
				case <-resume:
					installed.Store(true)
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}}}, nil
		},
		Check: func(context.Context, string) (web.TeamEngine, error) {
			return web.TeamEngine{ID: "codex", Installed: web.Yes, SignedIn: web.No, Ways: []web.SignInWay{{ID: "usual", Name: "Sign in"}}}, nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.install.checks.0.ready", false)
	p.shows("workers.0.canInstall", true)
	if count.Load() != 0 {
		t.Fatal("installed before click")
	}
	press := func() fields { return p.do("team", "install", fields{"engine": "codex"}) }
	p.says(press(), "done")
	p.shows("workers.0.reason", "Could not install Codex. Try again.")
	p.says(press(), "done")
	p.shows("workers.0.reason", "Installing Codex…")
	p.says(press(), "refused")
	close(resume)
	p.shows("workers.0.installed", true)
	p.shows("workers.0.ways.0.name", "Sign in")
	p.shows("places.install.checks.0.ready", true)
	p.says(press(), "refused")
}
