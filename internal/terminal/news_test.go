package terminal

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// both is a conversation "c2" that another window speaks in too.
type both struct {
	mu     sync.Mutex
	past   []Past
	events chan Event // of the running reply, nil when none runs
	news   chan News
}

func (b *both) set(events chan Event, past ...Past) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.past, b.events = past, events
}

func together(t *testing.T) (*both, *world, *seat) {
	w, needs := joined()
	b := &both{news: make(chan News), past: []Past{{FromUser: true, Text: "Before"}, {Pieces: []PastPiece{{Text: "First words."}}}}}
	needs.StopReply = func(context.Context, string, string) error { return nil }
	needs.News = func(context.Context) <-chan News { return b.news }
	needs.OpenConversation = func(_ context.Context, id string) ([]Past, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if id == "c1" {
			return []Past{{FromUser: true, Text: "Something else"}}, nil
		}
		return b.past, nil
	}
	needs.Follow = func(ctx context.Context, id string) (<-chan Event, bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if id != "c2" || b.events == nil {
			return nil, false
		}
		all, own := b.events, make(chan Event) // everybody has a stream of their own
		go func() {
			defer close(own)
			for {
				select {
				case e, more := <-all:
					if !more {
						return
					}
					own <- e
				case <-ctx.Done():
					return
				}
			}
		}()
		return own, true
	}
	s := sit(t, needs)
	return b, w, s
}

func (s *seat) open(title string) {
	s.t.Helper()
	s.menu("Conversations")
	s.sees(title)
	s.pass(time.Second)
	s.click(title)
}

// A reply that the other window begins in the conversation on the screen comes
// by itself, with its question; what is being written here stays.
func TestOtherWindowSpeaksHere(t *testing.T) {
	b, w, s := together(t)
	s.open("Fix the date")
	s.sees("First words.")
	s.press("my own words")
	s.sees("my own words")

	// The reply runs already, but its message is not saved yet.
	events := make(chan Event)
	b.set(events, b.past...)
	b.news <- News{Conversation: "c2", Kind: ReplyBegan}
	time.Sleep(20 * time.Millisecond)
	b.set(events, append(b.past, Past{FromUser: true, Text: "From the page", Turn: "from-page", Running: true})...)
	s.sees("▌ From the page")
	s.sees("[ Stop ]")
	s.sees("my own words")
	events <- Event{Kind: TextPiece, Text: "It streams"}
	s.sees("It streams")
	events <- Event{Kind: Question, QuestionID: "q", Text: "May I?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No"}}}
	b.news <- News{Conversation: "c2", Kind: ReplyAsks}
	s.sees("[ Yes ]")
	s.pass(time.Second)
	s.click("[ Yes ]")
	if a := <-w.answers; a != [2]string{"c2", "q=y"} {
		t.Fatalf("answered %q", a)
	}
	b.news <- News{Conversation: "c2", Kind: ReplyGoesOn}
	past := append(b.past[:3:3], Past{Pieces: []PastPiece{{Text: "It streams"}}})
	past[2].Running = false
	b.set(nil, past...)
	b.news <- News{Conversation: "c2", Kind: ReplyEnded}
	events <- Event{Kind: Finished}
	close(events)
	s.sees("Ready")

	// One that was over before anybody could follow it is there as well.
	b.set(nil, append(past, Past{FromUser: true, Text: "A short one"}, Past{Pieces: []PastPiece{{Text: "Short reply."}}})...)
	b.news <- News{Conversation: "c2", Kind: ReplyBegan}
	b.news <- News{Conversation: "c2", Kind: ReplyEnded}
	s.sees("Short reply.")
	s.sees("my own words")
	if n := strings.Count(s.glass.text(), "It streams"); n != 1 {
		t.Fatalf("the reply stands there %d times:\n%s", n, s.glass.text())
	}
}

// A question that waits in another conversation has a button, and one click
// leads to it.
func TestQuestionWaitsElsewhere(t *testing.T) {
	b, _, s := together(t)
	events := make(chan Event)
	b.set(events, Past{FromUser: true, Text: "From the page", Running: true})
	b.news <- News{Conversation: "c2", Kind: ReplyBegan}
	s.sees("[ At work in another conversation ]")
	b.news <- News{Conversation: "c2", Kind: ReplyAsks}
	s.sees("[ A question waits ]")
	s.menu("Conversations")
	s.sees("asks you")
	s.pass(time.Second)
	s.click("[ A question waits ]")
	s.sees("▌ From the page")
	events <- Event{Kind: Question, QuestionID: "q", Text: "May I?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	s.sees("[ Yes ]")
	s.loses("[ A question waits ]")
	b.news <- News{Conversation: "c2", Kind: ReplyEnded}
	events <- Event{Kind: Finished}
	close(events)
	s.sees("Ready")
}

// A message that was refused because the other window was first is not lost.
func TestOtherWindowWasFirst(t *testing.T) {
	b, w, s := together(t)
	s.open("Fix the date")
	s.sees("First words.")
	s.say(w, "Mine")
	events := make(chan Event)
	b.set(events, append(b.past, Past{FromUser: true, Text: "From the page", Running: true})...)
	b.news <- News{Conversation: "c2", Kind: ReplyBegan}
	w.stream <- Event{Kind: Failed, Text: "The last message is still being answered."}
	close(w.stream)
	s.sees("▌ From the page")
	s.sees("[ + ] Mine")
	events <- Event{Kind: Finished}
	close(events)
	s.sees("Ready")
}

func TestNotices(t *testing.T) {
	_, needs := joined()
	needs.Says = func(context.Context) <-chan Said {
		all := make(chan Said, 3)
		all <- Said{Text: "This project was in Auto."}
		all <- Said{}
		all <- Said{Text: "It is in Manual now."}
		close(all)
		return all
	}
	s := sit(t, needs)
	s.sees("Good to know · 1 of 2")
	s.sees("This project was in Auto.")
	s.pass(time.Second)
	s.click("[ All right ]")
	s.sees("It is in Manual now.")
	s.pass(time.Second)
	s.click("[ All right ]")
	s.loses("Good to know")
}

// The look: a long question is folded, an answered one is short, a stopped reply
// has one line, a command stands without its shell, a list hangs.
func TestLook(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "Go")
	var long []string
	for i := range 30 {
		long = append(long, "+ line "+strconv.Itoa(i))
	}
	w.stream <- Event{Kind: Activity, Title: `Run /bin/bash -lc "printf \"hi\" > a.txt"`, State: ActivityStarted}
	w.stream <- Event{Kind: Activity, Title: `Run /bin/bash -lc "printf \"hi\" > a.txt"`, State: ActivityDone}
	s.sees(`✓ Run printf "hi" > a.txt`)
	w.stream <- Event{Kind: TextPiece, Text: "- " + strings.Repeat("word ", 25)}
	s.sees(" • word")
	s.sees("\n   word")
	w.stream <- Event{Kind: Question, QuestionID: "q", Text: "Change a.txt?\n" + strings.Join(long, "\n"),
		Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No"}}}
	s.sees("[ Show 19 more lines ]")
	s.show("A LONG QUESTION")
	s.pass(time.Second)
	s.click("[ Show 19 more lines ]")
	s.sees("line 29")
	s.pass(time.Second)
	s.click("[ No ]")
	s.sees("  → No")
	if strings.Contains(s.glass.text(), "line 29") || !strings.Contains(s.glass.text(), "? Change a.txt?") {
		t.Fatalf("the answered question is not short:\n%s", s.glass.text())
	}
	w.stream <- Event{Kind: Finished, Stopped: true, Facts: Facts{Engine: "one", Model: "large", Took: time.Second}}
	close(w.stream)
	s.sees("Stopped · Engine One · Large · 1.0 s")
	s.sees("Ready")
	s.show("ALL OF IT")
}

func TestStepWords(t *testing.T) {
	for title, want := range map[string]string{
		`Run /bin/bash -lc 'sudo true'`:      "Run sudo true",
		`Run /bin/zsh -lc "echo \$HOME \\n"`: `Run echo $HOME \n`,
		"Read README.md":                     "Read README.md",
		`Run bash -c "a" && rm x`:            `Run bash -c "a" && rm x`,
		`Run /bin/bash -lc "a" && echo "b"`:  `Run /bin/bash -lc "a" && echo "b"`,
		`Run /bin/bash -lc 'a' ; rm x; 'b'`:  `Run /bin/bash -lc 'a' ; rm x; 'b'`,
		`Run /bin/bash -lc 'it'\''s'`:        "Run it's",
	} {
		if got := stepWords(title); got != want {
			t.Errorf("%s: %s", title, got)
		}
	}
}

func TestLongWaitOnPage(t *testing.T) {
	b, w, s := together(t)
	events := make(chan Event)
	defer close(b.news)
	b.set(events, Past{FromUser: true, Running: true, Text: "Compare", Files: []File{{Path: "report.txt", Name: "report.txt"}}, Choice: Choice{EngineID: "one", ModelID: "small"}, Turn: "from-page"})
	s.open("Fix the date")
	s.sees("[ Stop ]")
	s.pass(21 * time.Second)
	s.tap("[ Stop and send again ]")
	s.sees("Stopping")
	events <- Event{Kind: Finished, Stopped: true}
	close(events)
	select {
	case m := <-w.sent:
		if m.Conversation != "c2" || m.Text != "Compare" || m.Model != "small" || len(m.Files) != 1 || m.Files[0].Path != "report.txt" {
			t.Fatalf("resent %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no retry")
	}
	<-w.turn
	s.ends(w, Event{Kind: Finished})
}
