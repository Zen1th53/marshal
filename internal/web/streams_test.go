package web_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"testing"
	"time"
)

// A browser opens at most six connections to one address, and each page of Marshal keeps
// one. With many pages open, those that nobody sees are asked to give theirs back, so that
// what is pressed still gets to Marshal in time.
func TestManyPagesLeaveRoomToSend(t *testing.T) {
	_, p := openWith(t, newOutside().needs())                               // this one is looked at, and keeps its stream
	browser := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 5}} // the sixth is the page above
	defer browser.CloseIdleConnections()
	ask := func(ctx context.Context, path string) (*http.Response, error) {
		q, _ := http.NewRequestWithContext(ctx, "GET", p.base+path, nil)
		q.Header.Set("Authorization", "Bearer "+p.bearer)
		return browser.Do(q)
	}
	for range 7 { // pages in the background
		opening, stop := context.WithTimeout(t.Context(), 3*time.Second)
		r, err := ask(opening, "/api/events")
		if err != nil {
			stop()
			t.Fatalf("a page does not open any more: %v", err)
		}
		go func() {
			defer stop()
			defer r.Body.Close()
			lines := bufio.NewScanner(r.Body)
			lines.Buffer(nil, 1<<20)
			for lines.Scan() {
				if lines.Text() == "event: rest" {
					return // as a page does that nobody sees
				}
			}
		}()
	}
	began := time.Now()
	soon, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	r, err := ask(soon, "/api/board")
	if err != nil {
		t.Fatalf("nothing leaves the page: %v", err)
	}
	_, _ = io.Copy(io.Discard, r.Body)
	r.Body.Close()
	if took := time.Since(began); took > time.Second {
		t.Errorf("a request waited %v for a connection", took)
	}
}

// A page that is asked to rest does so only while nobody sees it, says nothing of a lost
// connection, and connects again when it is looked at.
func TestAPageThatNobodySeesRests(t *testing.T) {
	_, p := openWith(t, newOutside().needs())
	b := newBrowser(t)
	b.run(`globalThis.left = 0; globalThis.AbortController = class { signal = {}; abort() { left++; } }`)
	feed := b.whole(p)
	feed()
	b.run(`globalThis.streams = 0; const plain = fetch; fetch = (path, ...rest) => { if (path === "/api/events") streams++; return plain(path, ...rest); };
	  globalThis.look = hidden => { document.hidden = hidden; document.dispatchEvent(new Event("visibilitychange")); }`)
	rest := func(want string) {
		t.Helper()
		b.run(`ringRest()`)
		if got := b.run(`left + " left, " + streams + " opened, offline " + !document.getElementById("offline").hidden`).String(); got != want {
			t.Errorf("%s; want %s", got, want)
		}
	}
	rest("0 left, 0 opened, offline false")
	b.run(`look(true)`)
	rest("1 left, 0 opened, offline false")
	b.run(`look(false)`)
	if got := b.run(`left + " left, " + streams + " opened"`).String(); got != "1 left, 1 opened" {
		t.Errorf("looked at again: %s", got)
	}
	feed()
	b.calm()
}

// Six pages in view at once hold every connection of the browser. Those beside the one that
// is used give theirs back too, and ask for a frame each second until they are used.
func TestAPageInViewBesideTheUsedOne(t *testing.T) {
	_, p := openWith(t, newOutside().needs())
	b := newBrowser(t)
	b.run(`globalThis.left = 0; globalThis.AbortController = class { signal = {}; abort() { left++; } }`)
	feed := b.whole(p)
	feed()
	b.run(`globalThis.streams = 0; globalThis.frames = 0; globalThis.answers = true; const plain = fetch;
	  fetch = (path, ...rest) => { if (path === "/api/events") streams++; if (path === "/api/board") { frames++; if (!answers) return Promise.reject(new Error("gone")); } return plain(path, ...rest); };
	  document.hasFocus = () => false;`)
	is := func(when, want string) {
		t.Helper()
		if got := b.run(`left + " left, " + streams + " opened, " + frames + " asked, offline " + !document.getElementById("offline").hidden`).String(); got != want {
			t.Errorf("%s: %s; want %s", when, got, want)
		}
	}
	b.run(`ringRest()`)
	is("asked to rest", "1 left, 0 opened, 0 asked, offline false")
	b.run(`timers()`)
	b.run(`timers()`)
	is("two seconds later", "1 left, 0 opened, 2 asked, offline false")
	b.run(`dispatchEvent(new Event("focus")); dispatchEvent(new Event("focus")); timers()`)
	is("used again", "1 left, 1 opened, 2 asked, offline false")
	feed()

	b.run(`ringRest()`)
	b.run(`document.hidden = true; document.dispatchEvent(new Event("visibilitychange")); timers()`)
	is("out of view", "2 left, 1 opened, 2 asked, offline false")
	b.run(`document.hidden = false; document.dispatchEvent(new Event("visibilitychange"))`)
	is("in view again", "2 left, 2 opened, 2 asked, offline false")
	feed()

	b.run(`ringRest(); answers = false`)
	b.run(`timers()`)
	is("without an answer", "3 left, 3 opened, 3 asked, offline false") // connecting tells what is wrong
	b.calm()
}
