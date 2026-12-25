package terminal

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The card under the conversation is a question of Marshal itself: about a crash,
// about what is missing for the first use, or about a memory. There is one at a
// time, and the next one comes in its place.

// note is the card with what its buttons do.
type note struct {
	entry screen.Entry
	do    []func()
}

func (n *note) button(label string, do func()) {
	n.entry.Choices = append(n.entry.Choices, screen.Button{ID: numbered(pressCard, len(n.do)), Label: label})
	n.do = append(n.do, do)
}

func (w *window) card() *screen.Entry {
	if n := w.note(); n != nil {
		return &n.entry
	}
	return nil
}

func (w *window) pressOnCard(i int) {
	if n := w.note(); n != nil && i < len(n.do) {
		w.moved = w.now() // another card may come under the pointer
		n.do[i]()
	}
}

func (w *window) note() *note {
	if w.at != w.main || w.main.turn != nil || w.busy {
		return nil
	}
	cuts := w.cuts()
	switch {
	case len(cuts) > 0 && w.main.conversation == "" && len(w.main.entries) == 0:
		return w.cutNote(cuts)
	case w.designed != nil:
		return w.designNote(w.designed)
	case len(w.notices) > 0:
		n := &note{entry: screen.Entry{Kind: screen.Question, Title: "Good to know", Text: w.notices[0]}}
		if more := len(w.notices); more > 1 {
			n.entry.Title += " · 1 of " + strconv.Itoa(more)
		}
		n.button("All right", func() { w.notices = w.notices[1:] })
		return n
	case w.crash != nil:
		return w.crashNote(*w.crash)
	case len(w.checks) > 0 && len(w.main.entries) == 0:
		return w.checkNote(w.checks)
	case len(w.waiting) > 0:
		return w.memoryNote(w.waiting)
	}
	return nil
}

// askNotices asks what Marshal has to say that belongs to no reply.
func (w *window) askNotices() {
	if w.needs.Told != nil {
		w.followTold()
		return
	}
	if w.needs.Notices == nil {
		return
	}
	w.later(func() func() {
		all := slices.DeleteFunc(slices.Clone(w.needs.Notices(w.ctx)), func(s string) bool { return strings.TrimSpace(s) == "" })
		return func() {
			if w.notices = all; len(all) > 0 {
				w.moved = w.now()
			}
		}
	})
}

func (w *window) memoryNote(waiting []Candidate) *note {
	c := waiting[0]
	n := &note{entry: screen.Entry{Kind: screen.Question, Title: "Remember this?", Text: c.Title, More: c.Body}}
	if old := c.replaces(); old != "" {
		n.entry.More = strings.TrimSpace(c.Body + "\n\n" + old)
	}
	if c.Kind != "" {
		n.entry.Title = "Remember this " + c.Kind + "?"
	}
	if len(waiting) > 1 {
		n.entry.Title += " 1 of " + strconv.Itoa(len(waiting))
	}
	for _, choice := range c.Choices {
		n.button(choice.Label, func() { w.decideMemory(c, choice.ID) })
	}
	return n
}

// replaces says which memory goes when this one is kept, "" for none.
func (c Candidate) replaces() string {
	if c.Replaces == nil {
		return ""
	}
	said := "It takes the place of “" + strings.TrimSpace(c.Replaces.Title) + "”"
	if body := strings.TrimSpace(c.Replaces.Body); body != "" && body != strings.TrimSpace(c.Replaces.Title) {
		return said + ", which says: " + body
	}
	return said + "."
}

func (w *window) decideMemory(c Candidate, choice string) {
	w.decided[c.ID] = true
	w.waiting = slices.DeleteFunc(slices.Clone(w.waiting), func(o Candidate) bool { return o.ID == c.ID })
	n := w.needs.Memory
	if n.Choose == nil && n.ChooseSeen == nil {
		return
	}
	w.later(func() func() {
		var err error
		failed := "This memory could not be kept or dropped. It waits again."
		if n.ChooseSeen != nil {
			if err = n.ChooseSeen(c.ID, choice, c.Changed); err != nil {
				failed = sentence(err)
			}
		} else {
			err = n.Choose(c.ID, choice)
		}
		return func() {
			if err != nil {
				delete(w.decided, c.ID)
				w.notice = failed
				w.askMemories()
			}
		}
	})
}

// askMemories asks which memories wait for the user.
func (w *window) askMemories() {
	if w.needs.Memory.Waiting == nil {
		return
	}
	w.later(func() func() {
		all, err := w.needs.Memory.Waiting()
		return func() {
			if err != nil && len(all) == 0 {
				return // what is known already stays
			}
			// The answer may be older than the last click.
			all = slices.DeleteFunc(slices.Clone(all), func(c Candidate) bool { return w.decided[c.ID] })
			first := func(c []Candidate) string {
				if len(c) == 0 {
					return ""
				}
				return c[0].ID
			}
			if first(all) != first(w.waiting) { // another card, or none
				w.moved = w.now()
			}
			w.waiting = all
		}
	})
}

// memoriesEvery is how often it is looked whether a memory on the card still waits.
const memoriesEvery = 2 * time.Second

// followMemories keeps the card right when a memory is kept, dropped or proposed in
// another window.
func (w *window) followMemories(each time.Duration) {
	n := w.needs.Memory
	if n.Waiting == nil {
		return
	}
	w.stream(func(ctx context.Context) {
		if n.WaitingChanged != nil {
			if changed := n.WaitingChanged(ctx); changed != nil {
				for range changed {
					w.post(w.askMemories)
				}
				return
			}
		}
		every := time.NewTicker(each)
		defer every.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-every.C:
			}
			w.post(func() {
				if len(w.waiting) > 0 {
					w.askMemories()
				}
			})
		}
	})
}

// followTold takes the sentences of Marshal as they come. The first one stays on
// the card while others come behind it.
func (w *window) followTold() {
	w.stream(func(ctx context.Context) {
		told := w.needs.Told(ctx)
		if told == nil {
			return
		}
		for s := range told {
			if strings.TrimSpace(s) == "" {
				continue
			}
			w.post(func() {
				if w.notices = append(w.notices, s); len(w.notices) == 1 {
					w.moved = w.now() // a card has come, or another one gave way
				}
			})
		}
	})
}

// needed are the checks that have to be made ready before the first message.
func needed(all []Check) []Check {
	return slices.DeleteFunc(slices.Clone(all), func(c Check) bool { return c.Ready || c.CanWait })
}

// line is a check in one line.
func (c Check) line() string {
	if c.Name == "" || c.Sentence == "" {
		return c.Name + c.Sentence
	}
	return c.Name + ": " + c.Sentence
}

// checkNote shows everything that is missing at once, with every button that helps.
func (w *window) checkNote(missing []Check) *note {
	n := &note{entry: screen.Entry{Kind: screen.Question, Title: "Before the first message"}}
	var lines []string
	for _, c := range missing {
		lines = append(lines, c.line())
		for _, one := range c.ways() {
			if len(c.Ways) > 0 {
				lines = append(lines, "  "+one.line())
			}
			if label, do := w.checkButton(one); do != nil {
				n.button(label, do)
			}
		}
	}
	n.entry.Text = strings.Join(lines, "\n")
	if len(missing) == 1 && len(missing[0].Ways) == 0 {
		n.entry.Text, n.entry.More = missing[0].Name, missing[0].Sentence
	}
	n.button("Look again", w.askFirstUse)
	n.button("Later", func() { w.checks = nil })
	return n
}

// ways are the checks with a button: the check itself, or those of which one is
// enough.
func (c Check) ways() []Check {
	if len(c.Ways) > 0 {
		return slices.DeleteFunc(slices.Clone(c.Ways), func(o Check) bool { return o.Ready })
	}
	return []Check{c}
}

// checkButton is the click that helps with a check, nil when there is none here.
func (w *window) checkButton(c Check) (string, func()) {
	switch b := c.Button; {
	case b == nil:
	case b.Web != "":
		return b.Label, func() { w.browse(b.Web) }
	case b.Step == StepGitName:
		if w.needs.Install.SaveGitName != nil {
			return b.Label, w.openGitName
		}
	case b.Step != "" && w.needs.Install.OpenFolder != nil:
		return b.Label, func() { w.openFiles(w.project.Folder, true) }
	}
	return "", nil
}

// askFirstUse looks for what is missing on this computer and in this folder.
func (w *window) askFirstUse() {
	if w.needs.Install.FirstUse == nil {
		return
	}
	w.later(func() func() {
		all := w.needs.Install.FirstUse(w.ctx)
		return func() {
			before := w.checks
			w.checks = needed(all)
			if !slices.EqualFunc(before, w.checks, func(a, b Check) bool { return a.Name == b.Name }) {
				w.moved = w.now()
			}
		}
	})
}

// goOnIn changes to another project folder.
func (w *window) goOnIn(folder string) {
	if w.needs.Install.OpenFolder == nil {
		return
	}
	// What is under way belongs to the folder it was begun in.
	if w.main.turn != nil || slices.ContainsFunc(w.jobs, func(k *talk) bool { return k.turn != nil }) {
		w.notice = "Something is still at work here. Change the folder when it has ended."
		return
	}
	w.page = nil
	w.leave("Marshal cannot work in this folder.", func() (func(), error) {
		err := w.needs.Install.OpenFolder(w.ctx, folder)
		return func() {
			w.show("", nil)
			w.web, w.waiting, w.jobs, w.results = "", nil, nil, nil
			w.cutReplies, w.cutWork, w.designed = nil, nil, nil
			w.askLast()
			w.askCuts()
			w.askResults()
			w.refresh()
			w.loadEngines()
			w.askLimits()
			w.askFirstUse()
			w.askMemories()
		}, err
	})
}

func (w *window) crashNote(q CrashQuestion) *note {
	n := &note{entry: screen.Entry{Kind: screen.Question, Title: "Crash report", Text: q.Sentence}}
	for _, c := range q.Choices {
		n.button(c.Label, func() {
			w.crash = nil
			if w.needs.Install.AnswerCrash == nil {
				return
			}
			w.later(func() func() {
				o := w.needs.Install.AnswerCrash(w.ctx, q.ID, c.ID)
				return func() {
					w.notice = o.Sentence
					w.askCrashed()
				}
			})
		})
	}
	n.button("What it holds", func() {
		w.openSheet(&sheet{title: "The report", wide: true, back: func() { w.page = nil },
			rows: func(width int) []row { return fieldRows(q.Fields, width) }})
	})
	return n
}

// askCrashed asks in the background whether an earlier run has crashed.
func (w *window) askCrashed() {
	if w.needs.Install.Crashed == nil {
		return
	}
	w.later(func() func() {
		q, o := w.needs.Install.Crashed(w.ctx)
		return func() {
			if o != nil {
				w.notice = o.Sentence
			}
			w.crash = q
			if q != nil {
				w.moved = w.now()
			}
		}
	})
}
