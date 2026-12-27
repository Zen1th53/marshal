package marshal

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// takeIn is the click that brings a branch in and the one that accepts it.
func takeIn(t *testing.T, r *root, p *page, branch string) {
	t.Helper()
	p.do("work", "bring", map[string]any{"id": branch})
	runs, err := r.work.Runs()
	if err != nil || len(runs) == 0 || runs[0].Branch != branch {
		t.Fatalf("not taken in: %+v %v", runs, err)
	}
	p.until("it on the page", rawHas(runs[0].ID))
	p.do("work", "accept", map[string]any{"id": runs[0].ID, "decision": p.version(runs[0].ID)})
}

// twoWait is a project of 1.0.8 with finished work on two branches.
func twoWait(t *testing.T) oldProject {
	o := newOldProject(t)
	o.branch("marshal/RUN-1/hours", "hours.txt")
	o.branch("marshal/RUN-1/prices", "prices.txt")
	o.base(`{"work_mode":"manual"}`, `{"State":"closed","Settings":{"work_mode":"manual"},"Tasks":[]}`)
	return o
}

// Old work that was taken in is not said to wait any more in either window, at once and without a new start.
func TestTakenInWorkDoesNotWait(t *testing.T) {
	o := twoWait(t)
	r := o.opened(t.TempDir())
	defer r.close()
	p, says := visit(t, r), r.needsOfTerminal(nil).Says(t.Context())
	waits := func(f frame) (string, string) { return f.notice("Make ") }
	p.until("both", func(f frame) bool { text, _ := waits(f); return strings.Count(text, "Make ") >= 2 })
	<-r.before.over
	takeIn(t, r, p, "marshal/RUN-1/hours")
	p.until("the one that is left", func(f frame) bool {
		text, button := waits(f)
		return text == workIsLeft+"\nMake prices.txt" && button == "Look at it tasks/branches"
	})
	takeIn(t, r, p, "marshal/RUN-1/prices")
	p.until("none", func(f frame) bool { text, _ := waits(f); return text == "" && len(f.Told) > 0 })
	for s := next(t, says); s.ID != earlierWork+"/marshal/RUN-1/prices" || !s.Gone; s = next(t, says) {
	}
}

// A notice that was put away does not come back when a part of its work is taken in.
func TestPutAwayStaysAwayAfterTakingIn(t *testing.T) {
	o, state := twoWait(t), t.TempDir()
	r := o.opened(state)
	defer func() { r.close() }()
	p := visit(t, r)
	p.until("both", func(f frame) bool { text, _ := f.notice("Make "); return strings.Count(text, "Make ") >= 2 })
	<-r.before.over
	r.before.mu.Lock()
	at := slices.IndexFunc(r.before.notes, func(n notice) bool { return strings.HasPrefix(n.id, earlierWork+"/") })
	id := r.before.notes[at].id
	r.before.mu.Unlock()
	r.before.putAway(id, false)
	p.until("it is away", func(f frame) bool { text, _ := f.notice("Make "); return text == "" })
	takeIn(t, r, p, strings.TrimPrefix(id, earlierWork+"/")) // what is left would have another ID
	time.Sleep(500 * time.Millisecond)                       // nothing tells that nothing comes
	if all := r.before.said(); strings.Contains(all, workIsLeft) {
		t.Errorf("it came back: %q", all)
	}
	r.close()
	r = o.opened(state)
	<-r.before.over
	if all := r.before.said(); strings.Contains(all, workIsLeft) || strings.Contains(all, "waits to be merged") {
		t.Errorf("it came back at the next start: %q", all)
	}
}

// The work that waits stands before the settings and the memories, at every start.
func TestWaitingWorkComesFirst(t *testing.T) {
	o, state := twoWait(t), t.TempDir()
	for start := range 3 {
		r := o.opened(state)
		<-r.before.over
		r.before.mu.Lock()
		var ids []string
		for _, n := range r.before.notes {
			ids = append(ids, n.id)
		}
		r.before.mu.Unlock()
		if len(ids) != 3 || !strings.HasPrefix(ids[0], earlierWork+"/") {
			t.Errorf("start %d: %q", start, ids)
		}
		r.close()
	}
}

func (f frame) told() []string {
	var all []string
	for _, n := range f.Told {
		all = append(all, strings.Join(append([]string{n.Text}, n.Lines...), "\n"))
	}
	slices.Sort(all)
	return all
}

// What was said of a project of 1.0.8 is said again at every start, with its buttons, until it
// is put away in one of the windows or is over.
func TestNoticesOfTheOldMarshalStay(t *testing.T) {
	o := newOldProject(t)
	o.branch("marshal/RUN-1/hours", "hours.txt")
	o.branch("marshal/RUN-1/prices", "prices.txt")
	o.base(`{"work_mode":"auto"}`, `{"State":"reviewing","Settings":{"work_mode":"auto"},"Tasks":[{"Branch":"marshal/RUN-1/hours"}]}`)
	state := t.TempDir()
	r := o.opened(state)
	defer func() { r.close() }()
	p := visit(t, r)
	// The mode, the run, its work, the memories and the settings.
	first := p.until("all of them", func(f frame) bool { return len(f.Told) == 5 })
	again := func(notices int) frame {
		t.Helper()
		r.close()
		r = o.opened(state)
		p = visit(t, r)
		if all := strings.Split(r.before.said(), "\n"); len(all) != notices {
			t.Errorf("%d notices are told, not %d: %q", len(all), notices, all)
		}
		return p.until("the notices on the page", func(f frame) bool { return len(f.Told) == notices })
	}
	f := again(5)
	if !slices.Equal(f.told(), first.told()) {
		t.Fatalf("not the same after a restart:\n%q\n%q", first.told(), f.told())
	}
	if _, button := f.notice("Make hours.txt"); button != "Look at it tasks/branches" {
		t.Errorf("the button is %q", button)
	}
	if _, button := f.notice("your settings of the earlier Marshal"); button != "Open Settings settings/" {
		t.Errorf("the button is %q", button)
	}

	// One is put away on the page, one in the terminal.
	for _, n := range f.Told {
		if strings.HasPrefix(n.Text, "This is what became of your settings") {
			p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "close-told", "value": n.Number, "request": "close"})
		}
	}
	window := r.needsOfTerminal(nil)
	says := window.Says(t.Context())
	for {
		if s := next(t, says); strings.HasPrefix(s.Text, "Auto is locked") {
			window.PutAway(t.Context(), s.ID)
			break
		}
	}
	p.until("the other three", func(f frame) bool { return len(f.Told) == 3 })
	f = again(3)
	if all := strings.Join(f.told(), "\n"); strings.Contains(all, "Auto is locked") || strings.Contains(all, "your settings") {
		t.Errorf("not the three that nobody put away: %q", all)
	}

	// Work that was merged meanwhile is not told, and what is left still is.
	r.close()
	o.run("merge", "-q", "--no-edit", "marshal/RUN-1/hours")
	r = o.opened(state)
	p = visit(t, r)
	p.until("what is left", func(f frame) bool {
		text, button := f.notice("Make prices.txt")
		return len(f.Told) == 3 && text == workIsLeft+"\nMake prices.txt" && button == "Look at it tasks/branches"
	})

	// An older Marshal that is open names its work as held, and nothing twice.
	r.close()
	end := o.opens()
	defer func() { end() }()
	r = o.opened(state)
	p = visit(t, r)
	p.until("that it is open", func(f frame) bool {
		is, _ := f.notice("has this folder open too")
		held, _ := f.notice("prices.txt")
		return is != "" && held != ""
	})
	if all := r.before.said(); strings.Contains(all, workIsLeft) || strings.Contains(all, "not continued here") || strings.Count(all, "prices.txt") != 1 {
		t.Errorf("not once, and as held: %q", all)
	}
	end()
	end = func() {}
	p.until("the same three when it has ended", func(f frame) bool {
		text, button := f.notice("Make prices.txt")
		return len(f.Told) == 3 && strings.HasPrefix(text, workIsLeft) && button != ""
	})
	r.close()
	o.run("merge", "-q", "--no-edit", "marshal/RUN-1/prices")
	r = o.opened(state)
	if all := r.before.said(); strings.Contains(all, "prices.txt") {
		t.Errorf("merged work is told: %q", all)
	}
}

// What Marshal has to say while the page is open comes to it, once.
func TestNoticeComesToTheOpenPage(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	r.before.tell("Something has happened.")
	p.until("the notice", func(f frame) bool { return len(f.Notices) == 1 && f.Notices[0] == "Something has happened." })
	r.before.tell("And another thing.")
	p.until("both", func(f frame) bool { return len(f.Notices) == 2 })
}

// said is all that was said beside the replies, a notice in a line.
func (e *earlier) said() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var all []string
	for _, n := range e.notes {
		all = append(all, n.text)
	}
	return strings.Join(all, "\n")
}

// notice is the text and the lines of one that the page shows, and the button with where it
// leads; "" when it is not there.
func (f frame) notice(part string) (text, button string) {
	for _, n := range f.Told {
		if text = strings.Join(append([]string{n.Text}, n.Lines...), "\n"); strings.Contains(text, part) {
			if n.Look != nil {
				button = n.Look.Button + " " + n.Look.Section + "/" + n.Look.Detail
			}
			return text, button
		}
	}
	return "", ""
}

// What the user puts away in the terminal goes from the page too, and stays away while it
// only changes. When it was over and begins again, it is told anew.
func TestPutAwayInTheTerminalGoesFromThePage(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	window := r.needsOfTerminal(nil)
	says := window.Says(t.Context())
	p, _ := startPage(t, r)
	r.before.say(notice{id: "one", text: "First words"})
	r.before.say(notice{id: "two", text: "Another matter"})
	shows := func(f frame) string {
		var all []string
		for _, n := range f.Told {
			all = append(all, n.Text)
		}
		return strings.Join(all, "|")
	}
	p.until("both", func(f frame) bool { return shows(f) == "First words|Another matter" })
	for _, want := range []string{"First words", "Another matter"} {
		if s := next(t, says); s.Text != want {
			t.Fatalf("the terminal is told %+v", s)
		}
	}
	window.PutAway(t.Context(), "one")
	p.until("only the other one", func(f frame) bool { return shows(f) == "Another matter" })

	r.before.say(notice{id: "one", text: "Changed words"})
	r.before.say(notice{id: "two", text: "Another matter, changed"})
	f := p.until("the change of the other one", func(f frame) bool { return strings.Contains(shows(f), "matter, changed") })
	if shows(f) != "Another matter, changed" {
		t.Errorf("it came back: %q", shows(f))
	}
	// The terminal hears of neither: it would take its own click for the end of the thing.
	if s := next(t, says); s.ID != "two" || s.Gone {
		t.Fatalf("the terminal is told %+v", s)
	}

	r.before.say(notice{id: "one"})
	if s := next(t, says); s.ID != "one" || !s.Gone {
		t.Fatalf("the terminal is not told the end: %+v", s)
	}
	window.PutAway(t.Context(), "one") // a click that comes too late is about nothing
	r.before.say(notice{id: "one", text: "It is so again"})
	p.until("the new one", func(f frame) bool { return strings.Contains(shows(f), "It is so again") })
	if s := next(t, says); s.Text != "It is so again" {
		t.Fatalf("the terminal is told %+v", s)
	}
}

// A notice that is closed on the page goes from the terminal too, and stays away in both
// while it only changes.
func TestPutAwayOnThePageGoesFromTheTerminal(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	says := r.needsOfTerminal(nil).Says(t.Context())
	p, f := startPage(t, r)
	r.before.say(notice{id: "one", text: "First words"})
	f = p.until("the notice", func(f frame) bool { return len(f.Told) == 1 })
	if s := next(t, says); s.Text != "First words" {
		t.Fatalf("the terminal is told %+v", s)
	}
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "close-told", "value": f.Told[0].Number, "request": "close"})
	if s := next(t, says); s.ID != "one" || !s.Gone {
		t.Fatalf("the terminal is told %+v", s)
	}
	p.until("the end of the notice", func(f frame) bool { return len(f.Told) == 0 })

	r.before.say(notice{id: "one", text: "Changed words"})
	r.before.say(notice{id: "two", text: "Another matter"})
	if s := next(t, says); s.ID != "two" {
		t.Fatalf("the terminal is told %+v", s)
	}
	f = p.until("the other one", func(f frame) bool { return len(f.Told) > 0 })
	if len(f.Told) != 1 || f.Told[0].Text != "Another matter" {
		t.Fatalf("it came back: %+v", f.Told)
	}

	r.before.say(notice{id: "one"}) // the thing is over
	if s := next(t, says); s.ID != "one" || !s.Gone {
		t.Fatalf("the terminal is told %+v", s)
	}
	r.before.say(notice{id: "one", text: "It is so again"})
	if s := next(t, says); s.Text != "It is so again" {
		t.Fatalf("the terminal is told %+v", s)
	}
	p.until("the new one", func(f frame) bool { return len(f.Told) == 2 })
}

// The planned tasks that came over are told until none of them is left to build, over
// restarts too, with how many there still are.
func TestPlannedTasksAreToldUntilTheyAreGone(t *testing.T) {
	o, state := newOldProject(t), t.TempDir()
	o.base(`{"work_mode":"manual"}`, `{"State":"dispatching","Settings":{"work_mode":"manual"},"Tasks":[`+
		`{"PlanTaskID":"a","State":"queued","Title":"Wash the car"},{"PlanTaskID":"b","State":"queued","Title":"Fill the tank"}]}`)
	r := o.opened(state)
	defer func() { r.close() }()
	p := visit(t, r)
	told := func(want string) {
		t.Helper()
		p.until(want, func(f frame) bool {
			text, _ := f.notice("planned in the older Marshal")
			return strings.HasPrefix(text, want)
		})
	}
	told("2 tasks ")
	<-r.before.over
	tasks, err := r.work.Tasks()
	if err != nil || len(tasks) != 2 {
		t.Fatalf("%+v %v", tasks, err)
	}
	r.work.DropTask(tasks[0].ID)
	told("One task ")
	r.close()
	r = o.opened(state)
	p = visit(t, r)
	told("One task ")
	r.work.DropTask(tasks[1].ID)
	p.until("none", func(f frame) bool {
		text, _ := f.notice("planned in the older Marshal")
		return text == "" && len(f.Told) > 0
	})
	r.close()
	r = o.opened(state)
	<-r.before.over
	if all := r.before.said(); strings.Contains(all, "planned in the older Marshal") {
		t.Errorf("told again: %q", all)
	}
}
