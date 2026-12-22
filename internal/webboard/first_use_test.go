package webboard

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestFirstUseAction(t *testing.T) {
	b := fixtureReady()
	b.Limits = []vm.ProviderLimits{{Provider: "codex", Dispatch: true, State: vm.LimitNotInstalled}}
	s, source, log := startActing(t, b)
	f := boardFrame(t, s)
	req := actRequest{Action: FirstUseRecheck, Card: f.Act.Card, Token: f.Act.Tokens[FirstUseRecheck]}
	if req.Token == "" {
		t.Fatal("no recheck token")
	}
	body, _ := json.Marshal(req)
	for _, edit := range []func(http.Header){
		func(h http.Header) { h.Del("Authorization") },
		func(h http.Header) { h.Set("Origin", "https://other.invalid") },
	} {
		if r, _ := post(t, s, body, edit); r.StatusCode != 401 && r.StatusCode != 403 {
			t.Fatal(r.StatusCode)
		}
	}
	wrong := req
	wrong.Token = f.Act.Tokens[sayKey]
	forged, _ := json.Marshal(wrong)
	if r, _ := post(t, s, forged, nil); r.StatusCode != 409 {
		t.Fatal("accepted unrelated token", r.StatusCode)
	}
	extra := req
	extra.Text = "project text"
	bad, _ := json.Marshal(extra)
	if r, _ := post(t, s, bad, nil); r.StatusCode != 400 {
		t.Fatal(r.StatusCode)
	}
	changed := b
	changed.Limits = []vm.ProviderLimits{{Provider: "agy", Dispatch: true, State: vm.LimitNotInstalled}}
	source.set(changed)
	if r, _ := post(t, s, body, nil); r.StatusCode != 409 {
		t.Fatal(r.StatusCode)
	}
	changed = b
	changed.Top.Project = "other"
	source.set(changed)
	if r, _ := post(t, s, body, nil); r.StatusCode != 409 {
		t.Fatal(r.StatusCode)
	}
	if len(log.taken()) != 0 {
		t.Fatal("unauthorized or stale check reached sink")
	}
	source.set(b)
	if r, res := post(t, s, body, nil); r.StatusCode != 200 || res.Status != "done" || res.Text != "Done." {
		t.Fatal(r.StatusCode, res)
	}
	if r, _ := post(t, s, body, nil); r.StatusCode != 409 {
		t.Fatal("replay", r.StatusCode)
	}
	if got := log.taken(); len(got) != 1 || got[0].Kind != FirstUseRecheck || got[0].Revision != FirstUseBinding(f) {
		t.Fatal(got)
	}
	readonly, err := Start(source.get, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer readonly.Close()
	if r, _ := post(t, readonly, body, nil); r.StatusCode != 403 {
		t.Fatal("read-only Board", r.StatusCode)
	}
}

func TestFirstUseActionScope(t *testing.T) {
	f := FromBoard(fixtureReady())
	f.FirstUse = &FirstUse{Engines: []EngineReadiness{{Label: "Codex", State: "missing"}}}
	if FirstUseBinding(f) == "" {
		t.Fatal("no binding")
	}
	// The notice that a program is missing says what the card says.
	notice := f
	notice.Top.Inbox, notice.Inbox.Setup = 1, true
	if FirstUseBinding(notice) == "" {
		t.Fatal("the missing-program notice hid the card")
	}
	notice.Top.Inbox = 2
	if FirstUseBinding(notice) != "" {
		t.Fatal("the card covers another waiting item")
	}
	for _, edit := range []func(*Frame){
		func(f *Frame) { f.FirstUse = nil },
		func(f *Frame) { f.LastRun = true },
		func(f *Frame) { f.Top.Run = "run" },
		func(f *Frame) { f.Top.Inbox = 1 },
		func(f *Frame) { f.NowLine.ChatQueued = true },
		func(f *Frame) { f.MarshalSays.Text = "reply" },
		func(f *Frame) {
			f.FirstUse = &FirstUse{Engines: []EngineReadiness{{State: "unknown"}, {State: "ready"}}}
		},
	} {
		other := f
		edit(&other)
		if FirstUseBinding(other) != "" {
			t.Fatal("check offered outside first use")
		}
	}
}
