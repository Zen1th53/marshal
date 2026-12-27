package web_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// The window closes while another window tells that a sign-in or a setting changed: a
// section that asks others to look again ends before they are waited for. Only the race
// detector sees when this breaks.
func TestClosingWhileAnotherWindowTells(t *testing.T) {
	t.Parallel()
	// A reading that ends a little after the window does.
	slow := func(ctx context.Context) {
		select {
		case <-ctx.Done():
			time.Sleep(5 * time.Millisecond)
		case <-time.After(time.Millisecond):
		}
	}
	for name, tells := range map[string]func(*web.Needs, chan struct{}){
		"sign-in": func(needs *web.Needs, told chan struct{}) {
			needs.Team.Changed = func(context.Context) <-chan struct{} { return told }
		},
		"setting": func(needs *web.Needs, told chan struct{}) {
			needs.Settings.Look = func(ctx context.Context) <-chan web.Look {
				looks := make(chan web.Look)
				go func() {
					for range told {
						select {
						case looks <- web.Look{}:
						case <-ctx.Done():
						}
					}
				}()
				return looks
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for i := range 30 {
				needs := newOutside().needs()
				needs.Team.Engines = func(ctx context.Context) ([]web.TeamEngine, error) { slow(ctx); return nil, nil }
				needs.Limits.Limits = func(ctx context.Context) ([]web.Account, error) { slow(ctx); return nil, nil }
				told := make(chan struct{})
				tells(&needs, told)
				w, err := web.New().Serve(0, needs)
				if err != nil {
					t.Fatal(err)
				}
				end, ended := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(ended)
					defer close(told)
					for {
						select {
						case told <- struct{}{}:
							time.Sleep(time.Duration(i%5) * 300 * time.Microsecond)
						case <-end:
							return
						}
					}
				}()
				time.Sleep(time.Duration(5+i%7) * time.Millisecond)
				w.Close()
				close(end)
				<-ended
			}
		})
	}
}

func TestCloseMarshal(t *testing.T) {
	t.Parallel()
	var closed atomic.Int32
	needs := newOutside().needs()
	needs.Close = func() { closed.Add(1) }
	events := told(&needs)
	_, p := openWith(t, needs)
	p.tell(fields{"action": "send", "text": "Begin"})
	events <- web.Event{Kind: web.TextPiece, Text: "Here"}
	p.shows("answering", true)
	b := newBrowser(t)
	b.whole(p)
	b.run(`document.querySelector("#console-close").click()`)
	b.says(`document.body.textContent`, "Closing Marshal stops the work that is running.")
	b.run(`press(document.body, "Stay")`)
	if closed.Load() != 0 {
		t.Fatal("Stay closed Marshal")
	}
	b.run(`document.querySelector("#console-close").click()`)
	b.run(`press(document.body, "Stop the work and close")`)
	if closed.Load() != 1 {
		t.Fatal("the window did not ask Marshal to close")
	}
	b.run(`cut()`)
	checkClosed(t, b)

	var busy atomic.Bool
	needs.Busy = busy.Load
	_, other := openWith(t, needs)
	busy.Store(true)
	if other.do("window", "close", nil)["confirm"] != true || closed.Load() != 1 {
		t.Fatal("work in another window was not protected")
	}
	busy.Store(false)
	other.says(other.do("window", "close", nil), "done")
	if closed.Load() != 2 {
		t.Fatal("idle Marshal did not close")
	}
}

func checkClosed(t *testing.T, b *browser) {
	t.Helper()
	b.run(`timers(); timers()`)
	b.says(`document.querySelector("#console-offline").textContent`, "Marshal is closed. Start it again in this folder to go on.")
	b.says(`document.querySelector("#console-retry-now").hidden`, "true")
	b.calm()
}

func TestClosingPages(t *testing.T) {
	needs := newOutside().needs()
	needs.Close = func() {}
	w, p := openWith(t, needs)
	first, other := newBrowser(t), newBrowser(t)
	first.whole(p)
	feed := other.whole(p)
	first.run(`document.querySelector("#console-close").click()`)
	first.run(`cut()`)
	checkClosed(t, first)
	w.Closing()
	feed()
	checkClosed(t, other)
	w.Close()
	p.until("shutdown", func(f frame) bool { return f.Closing })
}

func TestRemovedInAnotherWindow(t *testing.T) {
	w, p := open(t, newOutside())
	b := newBrowser(t)
	feed := b.whole(p)
	w.Removed()
	w.Closing()
	feed()
	b.run(`timers()`)
	b.says(`document.querySelector("#console-offline").textContent`, "Marshal was removed.")
	b.says(`document.querySelector("#console-retry-now").hidden`, "true")
	p.shows("removed", true)
}

func TestOrdersDuringRemoval(t *testing.T) {
	n := newOutside().needs()
	var closed atomic.Bool
	var window kept[*web.Window]
	n.Close = func() {
		if window.get().Removing() {
			t.Error("removal started inside an active order")
		}
		closed.Store(true)
	}
	n.Install.Uninstall = func() error {
		if !window.get().Removing() {
			t.Error("the removal request blocked itself")
		} else {
			window.get().Removed()
		}
		return nil
	}
	w, p := openWith(t, n)
	window.set(w)
	b, draw := drawn(t, p)
	if !w.Removing() || w.Removing() {
		t.Fatal("only one removal may start")
	}
	draw()
	const why = "Marshal is being removed."
	b.says(`document.querySelector("#console-offline").textContent`, why)
	for _, path := range []string{"/api/act", "/api/conversation", "/api/conversation/provider", "/api/conversation/file", "/api/copies", "/api/link"} {
		p.says(p.json("POST", path, fields{"action": "send", "text": "Begin", "request": "one"}), "refused", why)
	}
	p.says(p.do("window", "close", nil), "refused", why)
	if closed.Load() {
		t.Fatal("close reached the owner during removal")
	}
	w.RemovalFailed()
	draw()
	b.says(`document.querySelector("#console-offline").hidden`, "true")
	p.says(p.do("window", "close", nil), "done")
	if !closed.Load() {
		t.Fatal("orders did not resume")
	}
	p.says(p.do("install", "uninstall", fields{"confirmed": true}), "done")
	p.shows("removed", true)
	p.says(p.do("window", "close", nil), "refused")
}
