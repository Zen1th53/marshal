package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// glass is a small terminal: it keeps what the written bytes would show.
type glass struct {
	mu    sync.Mutex
	cells [][]string
	x, y  int
	all   strings.Builder
	each  func(at time.Time, text string) // is told every frame, when set
}

func newGlass(cols, rows int) *glass {
	g := &glass{cells: make([][]string, rows)}
	for y := range g.cells {
		g.cells[y] = make([]string, cols)
		g.erase(y)
	}
	return g
}

func (g *glass) erase(y int) {
	for x := range g.cells[y] {
		g.cells[y][x] = " "
	}
}

func (g *glass) Write(b []byte) (int, error) {
	n, err := g.write(b)
	g.mu.Lock()
	each := g.each
	g.mu.Unlock()
	if each != nil {
		each(time.Now(), g.text())
	}
	return n, err
}

func (g *glass) write(b []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.all.Write(b)
	for s := string(b); s != ""; {
		if s[0] == '\a' {
			s = s[1:]
			continue
		}
		if strings.HasPrefix(s, "\x1b]") { // told to the terminal, not painted
			s = s[strings.IndexByte(s, '\a')+1:]
			continue
		}
		if !strings.HasPrefix(s, "\x1b[") {
			char, rest, cells, _ := uniseg.FirstGraphemeClusterInString(s, -1)
			for i := range cells {
				g.cells[g.y][g.x+i] = "" // panics when a row is too long
			}
			g.cells[g.y][g.x] = char
			g.x += cells
			s = rest
			continue
		}
		end := 2 + strings.IndexFunc(s[2:], func(r rune) bool { return r >= '@' && r <= '~' })
		switch args := s[2:end]; s[end] {
		case 'H':
			_, _ = fmt.Sscanf(args, "%d;%d", &g.y, &g.x)
			g.x, g.y = g.x-1, g.y-1
		case 'J':
			for y := range g.cells {
				g.erase(y)
			}
		case 'K':
			g.erase(g.y)
		}
		s = s[end+1:]
	}
	return len(b), nil
}

func (g *glass) text() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var rows []string
	for _, row := range g.cells {
		rows = append(rows, strings.TrimRight(strings.Join(row, ""), " "))
	}
	return strings.Join(rows, "\n")
}

// find returns the cell label begins on, counted from 1 as a mouse report does.
func (g *glass) find(label string) (column, row int, ok bool) {
	for y, line := range strings.Split(g.text(), "\n") {
		if i := strings.Index(line, label); i >= 0 {
			return uniseg.StringWidth(line[:i]) + 1, y + 1, true
		}
	}
	return 0, 0, false
}

// seat is a user in front of a window whose other side is made up.
type seat struct {
	t      *testing.T
	head   *Head
	glass  *glass
	keys   *io.PipeWriter
	device *device.Device
	left   chan struct{}
	late   sync.Mutex // guards the clock
	clock  time.Time
	looked bool // time has passed since the last click
}

func sit(t *testing.T, needs Needs) *seat {
	in, keys := io.Pipe()
	s := &seat{t: t, glass: newGlass(100, 30), keys: keys, left: make(chan struct{}),
		clock: time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)}
	if err := needs.check(); err != nil {
		t.Fatal(err)
	}
	s.device = device.Attach(in, s.glass, 100, 30)
	w := newWindow(needs, s.device, true)
	w.now = func() time.Time {
		s.late.Lock()
		defer s.late.Unlock()
		return s.clock
	}
	s.head = New()
	s.head.window.Store(w)
	go func() {
		defer close(s.left)
		w.run(context.Background())
	}()
	t.Cleanup(func() { keys.Close(); <-s.left })
	return s
}

func (s *seat) pass(d time.Duration) {
	s.late.Lock()
	defer s.late.Unlock()
	s.clock, s.looked = s.clock.Add(d), true
}

func (s *seat) press(keys string) {
	s.t.Helper()
	if _, err := io.WriteString(s.keys, keys); err != nil {
		s.t.Fatal(err)
	}
}

func (s *seat) sees(what string) {
	s.t.Helper()
	s.until("see "+strconv.Quote(what), func() bool { return strings.Contains(s.glass.text(), what) })
}

func (s *seat) until(what string, is func() bool) {
	s.t.Helper()
	for end := time.Now().Add(5 * time.Second); !is(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			s.t.Fatalf("did not %s:\n%s", what, s.glass.text())
		}
	}
}

// click sends the bytes a terminal sends for one click on the middle of label. After
// pass the user has looked at what is there now, whatever came since; without it the
// click is as fast as a second one.
func (s *seat) click(label string) {
	s.t.Helper()
	s.sees(label)
	s.until("click "+label, func() bool {
		return s.within(func(w *window) bool {
			if s.looked && w.page != nil && w.page.waiting {
				return false // the label may still be that of something else
			}
			w.paint() // several things can be done between two paintings; the user clicks on the last one
			column, row, ok := s.glass.find(label)
			if !ok {
				return false
			}
			if s.looked {
				s.pass(settles)
				s.looked = false
			}
			column += uniseg.StringWidth(label) / 2
			s.take(w, fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", column, row, column, row))
			return true
		})
	})
}

// taken waits until the window has done all that was pressed.
func (s *seat) taken() {
	s.t.Helper()
	s.until("take what was pressed", func() bool {
		return s.within(func(w *window) bool { s.take(w, ""); return true })
	})
}

// within does something on the window's own goroutine, between two paintings, so that
// nothing from outside comes in the middle of it. It is false when the window is gone.
func (s *seat) within(do func(*window) bool) bool {
	w, did := s.head.window.Load(), make(chan bool, 1)
	w.post(func() { did <- do(w) })
	select {
	case is := <-did:
		return is
	case <-s.left:
		return false
	}
}

// take lets the window do what was pressed before, and then keys. The window takes keys
// and what comes from outside in any order; so without this what a test sends after a
// click could come first, and a click on a screen that has just changed does not count.
func (s *seat) take(w *window, keys string) {
	for _, bytes := range []string{keys, "\x1b[0n", "\x1b[0n"} { // the last two mean nothing: when the second is read, all before the first are events
		if bytes != "" {
			_, _ = io.WriteString(s.keys, bytes)
		}
	}
	for len(w.device.Events()) > 0 {
		e, open := <-w.device.Events()
		w.happened(e, open)
	}
}

func (s *seat) show(title string) { s.t.Logf("%s\n%s\n", title, s.glass.text()) }

// world is the made-up other side.
type world struct {
	sent    chan Message
	stream  chan Event
	turn    chan context.Context
	answers chan [2]string
	chosen  chan Choice
	opened  chan string
	browser chan string
}

func newWorld(folder string) (*world, Needs) {
	w := &world{make(chan Message, 1), make(chan Event), make(chan context.Context, 1), make(chan [2]string, 4),
		make(chan Choice, 4), make(chan string, 4), make(chan string, 4)}
	choice := Choice{EngineID: "one", ModelID: "large", Effort: "high"}
	return w, Needs{
		Send: func(ctx context.Context, m Message) <-chan Event {
			w.sent <- m
			stream := w.stream // a test may put another one there as soon as it has the turn
			w.turn <- ctx
			return stream
		},
		Answer: func(_ context.Context, question, choice string) error {
			w.answers <- [2]string{question, choice}
			return nil
		},
		Conversations: func(_ context.Context, find string) ([]Conversation, error) {
			var fit []Conversation
			for _, c := range []Conversation{
				{ID: "c1", Title: "Name the project's parts", At: time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)},
				{ID: "c2", Title: "Fix the date in the report", Note: "earlier version", At: time.Date(2025, 12, 30, 9, 41, 0, 0, time.Local)},
			} {
				if strings.Contains(strings.ToLower(c.Title), strings.ToLower(find)) {
					fit = append(fit, c)
				}
			}
			return fit, nil
		},
		OpenConversation: func(_ context.Context, id string) ([]Past, error) {
			w.opened <- id
			return []Past{
				{FromUser: true, At: time.Date(2025, 12, 30, 9, 40, 0, 0, time.Local), Text: "Which date is wrong?"},
				{At: time.Date(2025, 12, 30, 9, 41, 0, 0, time.Local), Text: "The one in the title.",
					Activities: []PastActivity{{Title: "Read report.md", State: ActivityDone}}, Facts: Facts{Engine: "Engine One", Model: "Large"}},
			}, nil
		},
		NewConversation: func(context.Context) error { w.opened <- ""; return nil },
		Engines: func(context.Context) ([]Engine, Choice, error) {
			return []Engine{
				{ID: "one", Name: "Engine One", Models: []Model{
					{ID: "large", Name: "Large", Efforts: []string{"low", "high"}}, {ID: "small", Name: "Small"}}},
				{ID: "two", Name: "Engine Two", Models: []Model{{ID: "swift", Name: "Swift", Efforts: []string{"low", "high"}}}},
			}, choice, nil
		},
		Choose:      func(_ context.Context, c Choice) error { choice = c; w.chosen <- c; return nil },
		Project:     func(context.Context) Project { return Project{"garden", folder} },
		WebAddress:  func(context.Context) string { return "http://127.0.0.1:4100" },
		OpenBrowser: func(_ context.Context, address string) error { w.browser <- address; return errors.New("no browser") },
	}
}

// The first path, by mouse, at 100x30.
func TestFirstPath(t *testing.T) {
	w, needs := newWorld("garden")
	s := sit(t, needs)
	s.sees("Engine One Large high")
	s.sees("Open in browser")
	s.show("START")

	s.press("What are the parts?")
	s.sees("What are the parts?")
	s.press("\x1b\rA short list, please.")
	s.sees("A short list, please.")
	s.show("MESSAGE WRITTEN")
	s.click("[ Send ]")
	if m := <-w.sent; m.Text != "What are the parts?\nA short list, please." {
		t.Fatalf("sent %q", m.Text)
	}
	w.stream <- Event{Kind: Thinking, On: true, Text: "Looking at the folders"}
	s.pass(2 * time.Second)
	s.sees("Thinking  2 s  Looking at the folders")
	s.show("THINKING")

	w.stream <- Event{Kind: Activity, Title: "Read README.md", State: ActivityStarted}
	s.sees("• Read README.md")
	w.stream <- Event{Kind: Activity, Title: "Read README.md", State: ActivityDone}
	s.sees("✓ Read README.md")
	w.stream <- Event{Kind: TextPiece, Text: "There are **three** parts: beds, pa"}
	s.sees("beds, pa")
	s.show("THE REPLY STREAMS IN")
	w.stream <- Event{Kind: TextPiece, Text: "ths and a\x1b[2J pond."}
	s.sees("There are three parts: beds, paths and a pond.")

	w.stream <- Event{Kind: Question, QuestionID: "q7", Text: "Write the list into README.md?",
		Choices: []QuestionChoice{{ID: "y", Label: "Yes, write it"}, {ID: "n", Label: "No"}}}
	s.sees("Waiting for your answer")
	s.show("QUESTION")
	s.pass(time.Second)
	s.click("[ Yes, write it ]")
	if a := <-w.answers; a != [2]string{"q7", "y"} {
		t.Fatalf("answered %q", a)
	}
	s.sees("  ✓ Yes, write it")

	w.stream <- Event{Kind: Finished, Facts: Facts{"Engine One", "Large", 1240, 86, 3200 * time.Millisecond}}
	close(w.stream)
	s.sees("Engine One · Large · 1,240 tokens in, 86 tokens out · 3.2 s")
	s.sees("Ready")
	s.show("FINISHED")

	s.pass(time.Second)
	s.click("[ Actions ]")
	s.sees("New conversation  ")
	s.show("ACTIONS")
	s.pass(time.Second)
	s.click("  Conversations")
	s.sees("Name the project's parts")
	s.show("CONVERSATIONS")
	s.press("date")
	s.until("lose the other row", func() bool { return !strings.Contains(s.glass.text(), "Name the project's parts") })
	s.pass(time.Second)
	s.click("Fix the date in the report")
	s.sees("The one in the title.")
	if id := <-w.opened; id != "c2" {
		t.Fatalf("opened %q", id)
	}
	s.show("AN EARLIER CONVERSATION")

	s.pass(time.Second)
	s.click("[ Model and effort ]")
	s.sees("Swift")
	s.pass(time.Second)
	s.click("Swift")
	if c := <-w.chosen; c != (Choice{EngineID: "two", ModelID: "swift", Effort: "high"}) {
		t.Fatalf("chose %+v", c)
	}
	s.sees("Engine Two Swift high")
	s.show("MODEL AND EFFORT")
	s.click("[ Close ]")

	s.click("Open in browser")
	if a := <-w.browser; a != "http://127.0.0.1:4100" {
		t.Fatalf("browser %q", a)
	}
	s.sees("The Web window is at http://127.0.0.1:4100")

	s.click("[ Quit ]")
	<-s.left
	if all := s.glass.all.String(); !strings.HasSuffix(all, "\x1b[?1049l") {
		t.Fatal("the terminal was not given back")
	}
}

// Stop cancels the turn and reads the stream to its end; a double click on Send
// does not stop; a file goes with a message.
func TestStopAndFile(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w, needs := newWorld(folder)
	s := sit(t, needs)
	s.sees("Engine One")
	s.click("[ + ]")
	s.sees("notes.txt")
	s.pass(time.Second)
	s.click("notes.txt")
	s.sees("[ notes.txt × ]")
	s.press("\x1b[200~Look\tat this\x1b[201~")
	s.sees("Look    at this")
	s.pass(time.Second)
	s.click("[ Send ]")
	m, ctx := <-w.sent, <-w.turn
	if m.Text != "Look\tat this" {
		t.Fatalf("sent %q", m.Text)
	}
	if len(m.Files) != 1 || m.Files[0] != (File{filepath.Join(folder, "notes.txt"), "notes.txt"}) {
		t.Fatalf("files %+v", m.Files)
	}
	s.click("[ Stop ]")
	w.stream <- Event{Kind: TextPiece, Text: "still here"}
	s.sees("still here")
	if ctx.Err() != nil {
		t.Fatal("the second half of a double click stopped the turn")
	}
	s.pass(time.Second)
	s.click("[ Stop ]")
	<-ctx.Done()
	w.stream <- Event{Kind: Failed, Text: "context canceled"}
	close(w.stream)
	s.sees("Stopped")
	s.sees("Ready")
	if strings.Contains(s.glass.text(), "canceled") {
		t.Fatal("a stop was shown as a failure")
	}
}

// What comes under the pointer after a click is not pressed by a second one.
func TestDoubleClicks(t *testing.T) {
	w, needs := newWorld("garden")
	s := sit(t, needs)
	s.click("[ Actions ]")
	s.sees("New conversation  ")
	s.pass(time.Second)
	column, row, _ := s.glass.find("  Model and effort")
	twice := strings.Repeat(fmt.Sprintf("\x1b[<0;%d;%dM", column+5, row), 2)
	s.press(twice)
	s.sees("Engine Two")
	s.press("\x1b") // Escape closes the list; the clicks before it are done then
	s.until("close the list", func() bool { return !strings.Contains(s.glass.text(), "Engine Two") })
	if len(w.chosen) > 0 {
		t.Fatal("a double click chose a model")
	}

	s.press("one")
	s.sees("one")
	s.pass(time.Second)
	s.click("[ Send ]")
	<-w.sent
	s.sees("[ Stop ]")
	s.press("two")
	s.sees("two")
	close(w.stream) // the reply ends just as Stop is clicked
	s.sees("[ Send ]")
	s.click("[ Send ]")
	s.press("!")
	s.sees("two!")
	if len(w.sent) > 0 {
		t.Fatal("a click on Stop sent the next message")
	}
}

// No size and no strange text breaks the window; nothing is wider than the
// screen (glass panics on that).
func TestSizes(t *testing.T) {
	_, needs := newWorld("garden")
	for cols := 1; cols <= 100; cols += 3 {
		for rows := 1; rows <= 30; rows += 4 {
			w := newWindow(needs, device.Attach(strings.NewReader(""), newGlass(cols, rows), cols, rows), true)
			w.cols, w.rows, w.web = cols, rows, "x"
			w.ctx = context.Background()
			w.draft.Insert("宽字 👩‍👩‍👧 e\u0301 " + strings.Repeat("long ", 80))
			w.files = []File{{"a", strings.Repeat("name", 30)}, {"b", "宽"}}
			k, t := w.main, &turn{cancel: func() {}}
			k.turn = t
			w.add(k, screen.Entry{Kind: screen.You, Text: "宽 question", Files: []string{"a"}})
			w.take(k, t, Event{Kind: TextPiece, Text: "# 标题\n```\ncode\there\n```\n[宽 " + strings.Repeat("宽字", 90) + "](https://example.org/" + strings.Repeat("x", 90) + ")"})
			w.take(k, t, Event{Kind: Question, Text: "Which?", Choices: []QuestionChoice{
				{ID: "1", Label: strings.Repeat("a long choice ", 20)}, {ID: "2", Label: "b"}, {ID: "3", Label: "c"}}})
			w.paint()
			w.needs.Press = func(context.Context, Button) string { return "" }
			w.fail(k, "It failed.", &Button{Title: strings.Repeat("宽 button ", 20)}, &SignInPlace{Engine: "one"})
			q := k.asking() // while it is open nothing moves
			q.Answer = "b"
			q.Rev++
			t.began, w.setup = false, strings.Repeat("宽 installing ", 20)
			w.style, w.styled = Look{Appearance: "light", StatusLine: []string{"clock", "turn", "engine", "project", "context", "limits"}}, true
			w.full, w.limits = "context 12%", strings.Repeat("宽", 60)
			w.paint()
			w.screen.Scroll(5)
			for _, kind := range []pageKind{menuPage, conversationsPage, enginesPage, filesPage} {
				w.page = &page{kind: kind, conversations: make([]Conversation, 60)}
				w.page.find.Insert(strings.Repeat("宽find", 20))
				w.paint()
			}
			long := strings.Repeat("宽 words ", 30)
			field := &editor.Text{}
			field.Set(strings.Repeat(long+"\n", 8))
			for _, f := range []*editor.Text{nil, field} {
				w.openSheet(&sheet{title: long, wide: f != nil, field: f, label: long, rows: func(width int) []row {
					deep := push(long, func() {})
					deep.Indent = 40
					rows := append(words(long, screen.Wrong, 4, width), item(long, long, nil), push(long, nil), title(long), deep, gap())
					return append(rows, lineRows(Changed{Lines: []DiffLine{{"added", 0, 1, long}, {"same", 1, 2, "\tx"}}}, width)...)
				}})
				w.paint()
				w.page.move(1)
				w.page.scroll(3)
				w.paint()
			}
			w.page, k.turn = nil, nil
			w.waiting = []Candidate{{ID: "m", Title: long, Body: long, Kind: long, Choices: []QuestionChoice{{ID: "k", Label: long}}}}
			w.paint()
			w.jobs = []*talk{{job: &job{title: long}, turn: t}, {job: &job{title: long}, turn: t}}
			w.at = w.jobs[0]
			w.paint()
			w.device.Close()
		}
	}
}

// joined is a needs whose messages alone say where they go, as the root is to
// connect it: nothing outside remembers the window's place.
func joined() (*world, Needs) {
	w, needs := newWorld("garden")
	needs.NewConversation, needs.Choose, needs.Answer = nil, nil, nil
	needs.AnswerIn = func(_ context.Context, conversation, question, choice string) error {
		w.answers <- [2]string{conversation, question + "=" + choice}
		return nil
	}
	levels := []Effort{{"l", "Quick"}, {"h", "Thorough"}}
	needs.Engines = func(context.Context) ([]Engine, Choice, error) {
		return []Engine{
			{ID: "one", Name: "Engine One", Usual: "large", Models: []Model{
				{ID: "large", Name: "Large", Levels: levels, UsualEffort: "h"}, {ID: "small", Name: "Small"}}},
			{ID: "two", Name: "Engine Two", Models: []Model{{ID: "swift", Name: "Swift", Levels: levels}}},
		}, Choice{}, nil
	}
	return w, needs
}

func (s *seat) say(w *world, text string) Message {
	s.t.Helper()
	s.sees("Ready")
	s.press(text)
	s.sees(text)
	s.pass(time.Second)
	s.click("[ Send ]")
	m := <-w.sent
	<-w.turn
	s.sees("[ Stop ]")
	return m
}

func (s *seat) sent(m Message, conversation, engine, model, effort string) {
	s.t.Helper()
	if got := [4]string{m.Conversation, m.Engine, m.Model, m.Effort}; got != [4]string{conversation, engine, model, effort} {
		s.t.Fatalf("the message went to %q", got)
	}
}

// Every message says where it goes, an answer names its conversation, and what
// is usual is shown by name but not sent as if it had been chosen.
func TestMessageSaysWhereItGoes(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.sees("Engine One Large Thorough")
	s.sent(s.say(w, "first"), "", "", "", "")
	w.stream <- Event{Kind: Question, Conversation: "c9", QuestionID: "q1", Text: "Go on?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	s.sees("[ Yes ]")
	s.pass(time.Second)
	s.click("[ Yes ]")
	if a := <-w.answers; a != [2]string{"c9", "q1=y"} {
		t.Fatalf("answered %q", a)
	}
	w.stream <- Event{Kind: Finished, Conversation: "c9"}
	close(w.stream)
	s.sees("Ready")

	s.pass(time.Second)
	s.click("[ Model and effort ]")
	s.sees("● Thorough")
	s.pass(time.Second)
	s.click("Quick")
	s.sees("Engine One Large Quick")
	s.click("[ Close ]")
	s.until("close the list", func() bool { return !strings.Contains(s.glass.text(), "● Quick") })
	s.pass(time.Second)
	s.click("[ Model and effort ]") // the list comes again, with nothing chosen
	s.sees("● Quick")
	s.pass(time.Second)
	s.click("[ Close ]")
	w.stream = make(chan Event)
	s.sent(s.say(w, "second"), "c9", "one", "large", "l")
	close(w.stream)
	s.sees("Ready")

	s.pass(time.Second)
	s.click("[ New conversation ]")
	s.sees("in garden")
	w.stream = make(chan Event)
	s.sent(s.say(w, "third"), "", "one", "large", "l")
	close(w.stream)
	s.sees("Ready")
}

// The address is asked for at the click. A reply that was stopped is marked when
// its conversation is opened again, and the next message goes there.
func TestAddressAndStoppedReply(t *testing.T) {
	w, needs := joined()
	asked := make(chan int, 1)
	asked <- 0
	needs.WebAddress = func(context.Context) string {
		n := <-asked + 1
		asked <- n
		return fmt.Sprintf("http://127.0.0.1:4100/%d", n)
	}
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "Which date is wrong?"}, {Stopped: true}}, nil
	}
	s := sit(t, needs)
	for _, want := range []string{"/2", "/3"} { // the first told that there is a Web window
		s.click("Open in browser")
		if a := <-w.browser; !strings.HasSuffix(a, want) {
			t.Fatalf("browser %q", a)
		}
		s.sees("The Web window is at http://127.0.0.1:4100" + want)
	}
	s.pass(time.Second)
	s.click("[ Conversations ]")
	s.sees("Fix the date in the report")
	s.pass(time.Second)
	s.click("Fix the date in the report")
	s.sees("Which date is wrong?")
	s.sees("Stopped")
	s.sent(s.say(w, "next"), "c2", "", "", "")
	close(w.stream)
	s.sees("Ready")
}

// A line that came with the list of engines does not outlive it, also when a
// message was sent in the meantime.
func TestProgressOfTheListEndsWithIt(t *testing.T) {
	w, needs := joined()
	engines, listed := needs.Engines, make(chan struct{})
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) { <-listed; return engines(ctx) }
	s := sit(t, needs)
	s.sent(s.say(w, "early"), "", "", "", "")
	s.head.Progress("Setting up Engine Two…")
	s.sees("Setting up Engine Two…")
	w.stream <- Event{Kind: Thinking, On: true}
	s.press("x")
	s.sees(" x")
	s.sees("Setting up Engine Two…")
	close(listed)
	s.sees("· Waiting for the first word")
	if strings.Contains(s.glass.text(), "Setting up") {
		t.Fatal("the line outlived the list")
	}
	close(w.stream)
	s.sees("Ready")
}

// What is done before a reply is shown until the reply begins, also while only
// the engines are asked for; the button of a failure gives its click back.
func TestProgressAndButton(t *testing.T) {
	w, needs := joined()
	engines, listed := needs.Engines, make(chan struct{})
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) { <-listed; return engines(ctx) }
	pressed := make(chan Button, 1)
	needs.Press = func(_ context.Context, b Button) string { pressed <- b; return "The page is open." }
	s := sit(t, needs)
	gone := func(what string) {
		t.Helper()
		s.until("lose "+what, func() bool { return !strings.Contains(s.glass.text(), what) })
	}
	s.sees("Ready")
	s.head.Progress("Setting up Engine One…")
	s.sees("Setting up Engine One…")
	close(listed)
	gone("Setting up")
	s.head.Progress("Nobody waits for this")

	s.say(w, "hello")
	s.head.Progress("Installing what Engine One needs…")
	s.sees("Getting ready")
	w.stream <- Event{Kind: Thinking, On: true}
	s.pass(90 * time.Second)
	s.sees("Installing what Engine One needs…  90 s")
	if strings.Contains(s.glass.text(), "Nobody") {
		t.Fatal("a line was shown while nothing was waited for")
	}
	s.show("PROGRESS")
	w.stream <- Event{Kind: Thinking, On: true, Text: "Hm"}
	gone("Installing")
	s.head.Progress("Installing once more")
	s.sees("Installing once more")
	s.head.Progress("")
	gone("Installing")
	help := Button{"Get Node.js", "page https://example.org"}
	w.stream <- Event{Kind: Failed, Text: "Engine One needs Node.js.", Button: &help}
	close(w.stream)
	s.sees("Ready")
	s.show("FAILURE WITH A BUTTON")
	if strings.Contains(s.glass.text(), help.Does) {
		t.Fatal("what the click does was shown")
	}
	s.pass(time.Second)
	s.click("[ Get Node.js ]")
	if b := <-pressed; b != help {
		t.Fatalf("pressed %+v", b)
	}
	s.sees("The page is open.")
}
