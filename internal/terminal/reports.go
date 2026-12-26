package terminal

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// Pages that only tell something: how the engines stand and what is left of their
// limits, this computer, and what Marshal has done.

func (w *window) openStates() {
	n := w.needs
	var states []EngineState
	var limits []Limit
	var computer []Reading
	var p *page
	look := func() {
		if p.waiting {
			return
		}
		w.load(p, "Not everything could be found out.", func() (func(), error) {
			var got []EngineState
			var left []Limit
			var here []Reading
			var err, err2, err3 error
			if n.LimitList != nil { // first: only an engine that was asked says that it tells none
				left, err2 = n.LimitList(w.ctx)
			}
			if n.EngineStates != nil {
				got, err = n.EngineStates(w.ctx)
			}
			if n.Computer != nil {
				here, err3 = n.Computer(w.ctx)
			}
			for _, e := range []error{err2, err3} {
				if err == nil {
					err = e
				}
			}
			return func() {
				states, limits, computer = got, left, here
				w.askLimits() // the last line is not to say something else
			}, err
		})
	}
	// one looks at one engine anew; the others stay as they were.
	one := func(id string) {
		if p.waiting {
			return
		}
		w.load(p, "It could not be looked at just now.", func() (func(), error) {
			got, err := n.LookAtEngine(w.ctx, id)
			return func() {
				at := slices.IndexFunc(states, func(s EngineState) bool { return s.ID == id })
				if err != nil || at < 0 {
					return
				}
				changed := states[at].Usable != got.Usable
				states = slices.Clone(states)
				states[at] = got
				if changed { // what can be chosen has changed too
					w.loadEngines()
					w.askFirstUse()
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Engines and limits", wide: true, rows: func(width int) []row {
		var rows []row
		told, why := map[string]bool{}, false
		of := func(name string) {
			told[name] = true
			for _, l := range limits {
				if l.Engine == name {
					rows = append(rows, words(w.limitLine(l), screen.Normal, 2, width)...)
				}
			}
		}
		for _, s := range states {
			if len(rows) > 0 {
				rows = append(rows, gap())
			}
			tone := screen.Fine
			if !s.Usable {
				tone = screen.Wrong
			}
			rows = append(rows, title(s.Name))
			rows = append(rows, words(s.Sentence, tone, 2, width)...)
			rows = append(rows, words(strings.Join(slices.DeleteFunc([]string{s.Account, s.Version}, func(s string) bool { return s == "" }), between), screen.Quiet, 2, width)...)
			if l, now := w.usedUp(s.ID); now && !usedUpIn(limits, s.Name) {
				said := "A limit of it is used up. It is free again at " + w.clock(l.until) + "."
				if tells(limits, s.Name) {
					said += " These figures do not say so yet:"
				}
				rows = append(rows, words(said, screen.Wrong, 2, width)...)
			}
			of(s.Name)
			if none := strings.TrimSpace(s.NoLimits); none != "" && s.Usable && n.LimitList != nil && !tells(limits, s.Name) {
				rows, why = append(rows, words(none, screen.Quiet, 2, width)...), true
			}
			if s.SignedOut && n.SignIn != nil {
				r := push("Sign in to "+s.Name, func() {
					w.openSignIn(s.ID, s.Name, w.openStates, "Back to the engines", w.openStates, func() <-chan StepLine { return n.SignIn(w.ctx, s.ID) })
				})
				r.Indent = 2
				rows = append(rows, r)
			} else if label, do := w.checkButton(Check{Button: s.Button}); do != nil {
				r := push(label, do)
				r.Indent = 2
				rows = append(rows, r)
			}
			if n.LookAtEngine != nil && s.ID != "" {
				r := push("Look at "+s.Name+" now", func() { one(s.ID) })
				r.Indent = 2
				rows = append(rows, r)
			}
		}
		for _, l := range limits {
			if !told[l.Engine] {
				if len(rows) > 0 {
					rows = append(rows, gap())
				}
				rows = append(rows, title(l.Engine))
				of(l.Engine)
			}
		}
		if p.loads > 0 && !p.waiting && n.LimitList != nil && len(limits) == 0 && !why {
			rows = append(append(rows, gap()), words("No engine has told its limits. Some tell them once a conversation with them is open, others never do.", screen.Quiet, 0, width)...)
		}
		if len(computer) > 0 {
			rows = append(rows, gap(), title("This computer"))
		}
		for _, r := range computer {
			rows = append(rows, words(r.Name+": "+r.Value, screen.Normal, 2, width)...)
			rows = append(rows, words(r.Warning, screen.Wrong, 2, width)...)
			if r.From != "" {
				rows = append(rows, words("from "+r.From, screen.Quiet, 4, width)...)
			}
		}
		if !p.waiting {
			rows = append(rows, gap(), push("Look again", look))
		}
		return rows
	}})
	look()
}

// tells reports whether there is a limit of that engine. With several accounts the name of
// the account stands behind that of the engine.
func tells(limits []Limit, engine string) bool {
	return slices.ContainsFunc(limits, func(l Limit) bool { return l.Engine == engine || strings.HasPrefix(l.Engine, engine+" ") })
}

// usedUpIn reports whether the figures of an engine say themselves that a limit is used up.
func usedUpIn(limits []Limit, engine string) bool {
	return slices.ContainsFunc(limits, func(l Limit) bool { return l.Used >= 99.5 && tells([]Limit{l}, engine) })
}

// once takes away the second half of a name that says the same twice.
func once(name string) string {
	all := strings.Fields(name)
	if n := len(all) / 2; n > 0 && len(all)%2 == 0 && slices.Equal(all[:n], all[n:]) {
		all = all[:n]
	}
	return strings.Join(all, " ")
}

// limitLine is a limit with a bar of what is left.
func (w *window) limitLine(l Limit) string {
	const cells = 10
	left := min(max(100-l.Used, 0), 100)
	full := int(left/100*cells + 0.5)
	text := fmt.Sprintf("%s%s  %.0f%% left of the %s", strings.Repeat("█", full), strings.Repeat("░", cells-full), left, once(l.Name))
	if d := l.Resets.Sub(w.now()); !l.Resets.IsZero() && d > 0 {
		text += ", full again in " + span(d) + " (" + w.clock(l.Resets) + ")"
	}
	if !l.Asked.IsZero() && w.now().Sub(l.Asked) > time.Minute {
		text += ", as of " + w.clock(l.Asked)
	}
	return text
}

func span(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		if h := int(d.Hours()) % 24; h > 0 {
			return fmt.Sprintf("%d days %d h", int(d.Hours())/24, h)
		}
		return fmt.Sprintf("%d days", int(d.Hours())/24)
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d min", max(int(d.Minutes()), 1))
}

// openSignIn signs in to an engine and shows what goes on. When it is over, the button
// next does then. engine is its ID.
func (w *window) openSignIn(engine, name string, back func(), next string, then func(), signIn func() <-chan StepLine) {
	var lines []StepLine
	over := false
	p := w.openSheet(&sheet{title: strings.TrimSuffix("Sign in to "+name, " to "), wide: true, back: back, rows: func(width int) []row {
		var rows []row
		for _, l := range lines {
			tone := screen.Normal
			if l.Done {
				tone = screen.Fine
			} else if l.Failed {
				tone = screen.Wrong
			}
			rows = append(rows, words(l.Line, tone, 0, width)...)
			if l.Web != "" {
				rows = append(rows, push("Open the page", func() { w.browse(l.Web) }))
			}
		}
		if over {
			rows = append(rows, gap(), push(next, then))
		}
		return rows
	}})
	p.waiting = true
	w.later(func() func() {
		stream := signIn()
		if stream != nil {
			for l := range stream {
				w.post(func() {
					lines, w.moved = append(lines, l), w.now()
					over = l.Done || l.Failed
				})
			}
		}
		return func() {
			p.waiting = false
			if !over {
				lines, over = append(lines, StepLine{Line: "The sign-in broke off.", Failed: true}), true
			}
			last := lines[len(lines)-1]
			if w.page != p {
				w.notice = last.Line
			}
			if last.Done { // it can be another account now, with room of its own
				w.works(engine)
				w.askLimits()
			}
			w.loadEngines()
			w.askFirstUse()
		}
	})
}

// journalMost is how many lines of the journal are shown.
const journalMost = 300

// openActivity shows what is at work and what Marshal has done, the newest first.
func (w *window) openActivity() {
	var done []JournalLine
	read := false
	var p *page
	look := func() {
		w.load(p, "What was done could not be read.", func() (func(), error) {
			got, err := w.needs.Journal(w.ctx, journalMost)
			return func() {
				if err == nil || len(got) > 0 {
					done, read = got, true
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Activity", wide: true, rows: func(width int) []row {
		rows := []row{push("Look again", look)}
		var at []row
		if w.main.turn != nil {
			at = append(at, item("The conversation on the screen", strings.ToLower(w.state(w.main)), func() { w.closePage(); w.look(w.main) }))
		}
		for _, k := range w.jobs {
			if k.turn != nil {
				at = append(at, item(k.job.title, strings.ToLower(w.state(k)), func() { w.closePage(); w.look(k) }))
			}
		}
		if len(at) > 0 {
			rows = append(append(rows, gap(), title("At work now")), at...)
		}
		rows = append(rows, gap(), title("What was done"))
		if read && len(done) == 0 {
			rows = append(rows, words("Nothing yet.", screen.Quiet, 0, width)...)
		}
		for _, l := range slices.Backward(done) {
			rows = append(rows, words(w.clock(l.At)+"  "+w.journalWords(l.Text), screen.Normal, 0, width)...)
		}
		return rows
	}})
	look()
}

// watchComputer measures this computer once a minute while workers are at work,
// and says once what is too much.
func (w *window) watchComputer() {
	if w.needs.Computer == nil {
		return
	}
	w.stream(func(ctx context.Context) {
		every := time.NewTicker(time.Minute)
		defer every.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-every.C:
			}
			w.post(func() {
				if len(w.running()) > 0 {
					w.askComputer()
				}
			})
		}
	})
}

func (w *window) askComputer() {
	if w.needs.Computer == nil {
		return
	}
	w.later(func() func() {
		all, _ := w.needs.Computer(w.ctx)
		return func() {
			var now []string
			for _, r := range all {
				if r.Warning != "" {
					now = append(now, r.Warning)
					if !slices.Contains(w.warnings, r.Warning) {
						w.notice = r.Warning
					}
				}
			}
			w.warnings = now
		}
	})
}

// askVersion asks quietly for a newer Marshal.
func (w *window) askVersion() {
	if w.needs.Install.NewVersion == nil || w.versions {
		return
	}
	w.versions, w.versionAt = true, w.now()
	w.later(func() func() {
		u := w.needs.Install.NewVersion(w.ctx)
		return func() {
			w.versions = false
			if !u.Newer {
				u.Version = ""
			}
			if u.Version != w.newer {
				w.newer, w.moved = u.Version, w.now()
			}
		}
	})
}

// askItems asks for the items of the status line that the window does not know.
func (w *window) askItems() {
	if w.needs.StatusItem == nil {
		return
	}
	var ask []string
	for _, i := range w.style.StatusLine {
		if !ownItems[i] {
			ask = append(ask, i)
		}
	}
	if len(ask) == 0 {
		return
	}
	w.later(func() func() {
		got := map[string]string{}
		for _, i := range ask {
			got[i] = strings.TrimSpace(w.needs.StatusItem(w.ctx, i))
		}
		return func() { w.items = got }
	})
}

var ownItems = map[string]bool{"project": true, "engine": true, "turn": true, "context": true, "limits": true, "clock": true,
	"workers": true, "tokens": true, "speed": true}
