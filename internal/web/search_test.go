package web_test

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// A search ends when nobody waits for its answer any more.
func TestASearchThatNobodyWaitsForEnds(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	begun, ended := make(chan string, 3), make(chan struct{})
	var again atomic.Bool
	needs.Conversation.Search = func(ctx context.Context, text string) ([]web.Found, error) {
		begun <- text
		if text == "new" || again.Load() {
			return []web.Found{{Conversation: "kept-2", Title: "Another"}}, nil
		}
		<-ctx.Done()
		close(ended)
		return nil, ctx.Err()
	}
	_, p := openWith(t, needs)
	ctx, leave := context.WithCancel(context.Background())
	q, _ := http.NewRequestWithContext(ctx, "POST", p.base+"/api/conversation", strings.NewReader(`{"action":"sessions","text":"old","request":"lost-0001"}`))
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	q.Header.Set("Origin", p.base)
	q.Header.Set("Content-Type", "application/json")
	left := make(chan struct{})
	go func() {
		defer close(left)
		if r, err := http.DefaultClient.Do(q); err == nil {
			r.Body.Close()
		}
	}()
	<-begun
	if got := p.json("POST", "/api/conversation", fields{"action": "sessions", "text": "new"}); at(got, "sessions.0.title") != "Another" {
		t.Errorf("the other search found %v", got)
	}
	leave()
	<-left
	<-ended
	// A page that only lost its connection asks once more under the same number.
	again.Store(true)
	if got := p.json("POST", "/api/conversation", fields{"action": "sessions", "text": "old", "request": "lost-0001"}); at(got, "sessions.0.title") != "Another" {
		t.Errorf("the search that was cut off is answered with %v", got)
	}
}

// Newer words do not wait for the search for the older ones.
func TestNewerWordsEndTheOlderSearch(t *testing.T) {
	b := newBrowser(t)
	b.module("talks", "console-sessions.js")
	b.run(`globalThis.slot = document.createElement("div"); globalThis.did = []; globalThis.left = 0;
	  globalThis.AbortController = class { signal = {aborted: false}; abort() { this.signal.aborted = true; left++; } };
	  const make = (tag, cls, text) => { const el = document.createElement(tag); el.className = cls || ""; if (text) el.textContent = text; return el; };
	  const button = (label, click) => { const el = make("button", "", label); el.addEventListener("click", click); return el; };
	  globalThis.dialog = talks.createConsoleSessions(slot, make, button, (body, signal) => { did.push(body.text || "all"); return body.text === "old" ? new Promise(() => {}) : Promise.resolve({status: "done", sessions: body.text ? [{id: "n", title: "Another"}] : []}); });
	  slot.querySelector("dialog").showModal = function () { this.open = true; }; slot.querySelector("dialog").close = function () { this.open = false; };
	  globalThis.type = words => { const field = slot.querySelector("input"); field.value = words; field.dispatchEvent({type: "input"}); timers(); };
	  dialog.open("here")`)
	b.run(`type("old")`)
	b.run(`type("new")`)
	b.says(`did.join() + left + slot.textContent`, "all,old,new1", "Another")
	b.calm()
}
