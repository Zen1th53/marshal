package web_test

import (
	"regexp"
	"testing"

	"github.com/dop251/goja"

	"github.com/Zen1th53/marshal/internal/web"
)

// TestFirstLoad opens the page while its scripts are still on their way, as in a
// browser. They come one by one, in the two orders that differ most, and the window
// tells the page something new between any two. A script that needs a later one
// without waiting for it breaks here, and what it breaks stays broken.
func TestFirstLoad(t *testing.T) {
	t.Parallel()
	type visit struct {
		talk string // "open", "asks" for a plan to approve, or "none"
		hash string
		lost string // a script that does not come the first time
		look string // a window that is narrow, light and wants no movement
	}
	visits := map[string]visit{
		"a conversation": {talk: "open"}, "a question": {talk: "asks"}, "nothing said yet": {talk: "none"},
		"a script that comes only the second time": {talk: "open", lost: "/console-thread.js"},
		"a narrow window without movement":         {talk: "asks", look: "small"},
	}
	for _, id := range []string{"tasks", "reviews", "architecture", "memory", "team", "limits", "activity", "logs", "host", "settings", "report", "guide"} {
		visits["the address of "+id] = visit{talk: "asks", hash: "#console/" + id}
	}
	for _, order := range []string{"newest", "oldest"} {
		for name, v := range visits {
			// A section is loaded in one way, whatever its name.
			if order == "oldest" && v.hash != "" && v.hash != "#console/tasks" && v.hash != "#console/architecture" {
				continue
			}
			t.Run(name+", "+order+" script first", func(t *testing.T) {
				t.Parallel()
				needs, play, _ := scripted()
				_, p := openWith(t, needs)
				switch v.talk {
				case "open":
					p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"})
					p.shows("thread.turns.0.prompt", "Old words")
				case "asks":
					p.tell(fields{"action": "send", "text": "Look"})
					play <- web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "May I go on with this plan?", Plan: "# Add a file\n\n1. Write it.",
						Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
					p.until("the question", func(f frame) bool { return f.Decision != nil })
				}
				firstLoad(t, p, order, v.hash, v.lost, v.look)(func(b *browser) {
					switch v.talk {
					case "open":
						b.says(theThread, "Old words", "Old reply")
						// The provider's part of the box, with the engine functions that it takes from an earlier script.
						b.says(`["cp-pick-model", "cx-functions"].map(c => document.querySelectorAll("#console-composer ." + c).length)`, "2,1") // the chip of a second model is there, unseen
					case "asks":
						b.says(theThread, "Look")
						b.says(`document.querySelector("#console-attention").querySelectorAll(".ck-plan .rd-head").map(n => n.textContent).join()`, "Add a file")
					}
					if v.hash == "" {
						b.says(`document.querySelectorAll("#console-composer .cc-input").length + " " + document.querySelector("#console-composer .cc-input").closest("[hidden]")`, "1 null")
						return
					}
					if words := b.says(`document.querySelectorAll("#console-map, #console-section, #console-logs, #console-health").filter(n => !n.hidden).map(n => n.textContent).join(" ")`); len(words) < 20 {
						t.Errorf("%s is empty: %q", v.hash, words)
					}
				})
			})
		}
	}
}

var notLoaded = regexp.MustCompile(`(?i).{0,40}could not (?:load|be loaded).{0,40}`)

// firstLoad lets every script in and looks at the page after each one.
func firstLoad(t *testing.T, p *page, order, hash, missing, small string) func(func(*browser)) {
	t.Helper()
	b := newBrowser(t)
	b.late = order
	b.js.Set("lost", missing)
	b.js.Get("location").ToObject(b.js).Set("hash", hash)
	if small != "" {
		b.run(`innerWidth = 380; matchMedia = asked => ({matches: /max-width|light|reduce\)/.test(asked), addEventListener() {}, removeEventListener() {}})`)
	}
	unheard := map[*goja.Promise]string{}
	b.js.SetPromiseRejectionTracker(func(one *goja.Promise, now goja.PromiseRejectionOperation) {
		if now == goja.PromiseRejectionHandle {
			delete(unheard, one)
			return
		}
		unheard[one] = one.Result().String()
		if o, is := one.Result().(*goja.Object); is && o.Get("stack") != nil {
			unheard[one] = o.Get("stack").String()
		}
	})
	feed := b.whole(p)
	came := []string{}
	look := func(couldNot bool) {
		t.Helper()
		b.calm()
		for _, why := range unheard {
			t.Errorf("nobody heard: %s", why)
		}
		words := notLoaded.FindString(b.run(`document.body.textContent`).String())
		if words != "" && !couldNot {
			t.Errorf("the page says %q", words)
		}
		// An error while a frame is drawn ends the stream, and the page says it is offline.
		if b.run(`document.querySelector("#offline").hidden`).String() != "true" {
			t.Error("the page is not connected any more: " + b.run(`document.querySelector("#offline").textContent`).String())
		}
		if t.Failed() {
			t.Fatalf("after %v", came)
		}
	}
	for quiet := 0; quiet < 3; {
		name := b.run(`arrive()`).String()
		if name == "" {
			quiet++
		} else {
			came, quiet = append(came, name), 0
		}
		look(missing != "")
		feed()
		b.run(`timers()`)
		look(missing != "")
	}
	look(false)
	if len(came) < 15 {
		t.Fatalf("only these scripts came: %v", came)
	}
	return func(more func(*browser)) {
		t.Helper()
		more(b)
		// Marshal goes and is there again: the page says so, and shows the same as before.
		b.run(`cut()`)
		b.says(`document.querySelector("#offline").hidden + " " + document.querySelector("#console-lead").textContent`, "false Showing the last known state.")
		b.run(`timers()`)
		feed()
		feed()
		b.run(`timers()`)
		look(false)
		more(b)
	}
}
