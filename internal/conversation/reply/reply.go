package reply

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/reply/thought"
)

// grace is how long a stopped engine may take to end its turn by itself.
const grace = 5 * time.Second

// Engine is the open engine session, as far as one turn needs it.
type Engine struct {
	Send       func(context.Context) <-chan Event
	Cancel     func() error
	QuestionID func(string) string // gives each request its public ID
	Added      <-chan Addition     // what the user adds meanwhile; it may be nil

	// SoFar gets what has arrived, not more often than Every and only when something came.
	// The caller may keep nothing of it but copies. It may be nil.
	SoFar func(Result)
	Every time.Duration
}

// Part is a piece of the reply in the order it arrived. Exactly one field is set.
type Part struct {
	Text     string
	Thought  string // what the engine thought before what comes next
	Activity *Activity
	Question *Question
	Added    *Addition
}

// Result is the whole reply after the turn.
type Result struct {
	Parts       []Part
	Facts       Facts
	Context     Context  // the last that was told; empty when none was
	Notes       []string // plain sentences about the session
	Mode        string   // the permission mode the engine went over to last; empty when it stayed
	Steps       []Step   // the list that was told last; nil when none was, empty when it is gone
	Stopped     bool
	Failure     string  // a plain sentence when the turn failed
	Button      *Button // with Failure; nil when no click helps
	SignIn      *SignIn // with Failure; nil when a sign-in is not what helps
	Limit       *Limit  // with Failure, when it is a usage limit
	Missing     bool    // with Failure; the engine is not on this computer
	AccountGone bool    // the chosen account is gone, but the engine may have others
	Useless     bool    // with Failure; the same message would fail again
	Held        bool    // with Failure; Marshal kept the message back and the engine was not asked
	Broken      bool    // the engine did not end its turn; its session is of no use any more
}

type run struct {
	Result
	emit          func(Event)
	questionID    func(string) string
	text, thought strings.Builder
	thinking      bool
	open          bool // the last part is a thought that goes on
	more          bool // something came since SoFar was called last
}

// Run carries one turn: it sends, hands every event but the last to emit, and
// returns when the engine is done. Cancelling stop asks the engine to stop;
// what has arrived is kept. That the engine thinks is told only when the engine says so.
func Run(stop context.Context, engine Engine, emit func(Event)) Result {
	r := &run{emit: emit, questionID: engine.QuestionID}
	if stop.Err() != nil {
		r.Stopped = true
	} else {
		r.follow(stop, engine)
	}
	r.stopThinking()
	r.Parts = keptThoughts(r.Parts)
	if r.Stopped {
		r.Failure, r.Button, r.SignIn, r.Limit = "", nil, nil, nil
		r.Missing, r.AccountGone, r.Useless = false, false, false
	}
	if r.Stopped || r.Failure != "" {
		r.breakOpenActivities()
	}
	return r.Result
}

func (r *run) follow(stop context.Context, engine Engine) {
	// The engine's own context outlives stop, so that it can end its turn properly.
	life, end := context.WithCancel(context.WithoutCancel(stop))
	events := engine.Send(life)
	defer func() {
		end()
		go func() { // never leave the sender waiting
			for range events {
			}
		}()
	}()

	stopped := stop.Done()
	cancelled := make(chan error, 1)
	var late, look <-chan time.Time
	if engine.SoFar != nil {
		ticker := time.NewTicker(engine.Every)
		defer ticker.Stop()
		look = ticker.C
	}
	for {
		select {
		case <-look:
			if r.more {
				r.more = false
				engine.SoFar(r.soFar())
			}
		case <-stopped:
			stopped = nil
			r.Stopped = true
			late = time.After(grace)
			go func() { cancelled <- engine.Cancel() }()
		case err := <-cancelled:
			if err != nil {
				r.Broken = true
				return
			}
		case <-late:
			r.Broken = true
			return
		case added := <-engine.Added:
			r.more = true
			r.stopThinking()
			r.Parts = append(r.Parts, Part{Added: &added})
			r.emit(Event{Kind: Added, Addition: added})
		case ev, open := <-events:
			if !open {
				r.Broken = true
				r.Failure = "The engine stopped before its reply was finished."
				return
			}
			if r.take(ev) {
				return
			}
		}
	}
}

// take handles one event and reports whether it was the last.
func (r *run) take(ev Event) bool {
	r.more = true
	switch ev.Kind {
	case Text:
		if ev.Text == "" {
			return false
		}
		r.stopThinking()
		r.addText(ev.Text)
	case Anew:
		if !r.takeBack(ev.Text) {
			return false
		}
	case Thinking:
		if !ev.On {
			r.stopThinking()
			return false
		}
		if r.thinking && ev.Text == "" {
			return false
		}
		r.thinking = true
		r.addThought(ev.Text)
	case Progress, TriesAgain: // it is shown, but it is no part of the reply
		if ev.Text == "" {
			return false
		}
	case CommandQuiet: // neither is this
	case StepsTold: // the engine may think on
		r.Steps = append([]Step{}, ev.Steps...)
	case ContextFilled: // the engine may think on
		if ev.Context == (Context{}) {
			return false
		}
		r.Context = ev.Context
	case Note:
		if ev.Text == "" {
			return false
		}
		r.Notes = append(r.Notes, ev.Text)
	case ModeChanged: // the engine may think on
		if ev.Mode == "" {
			return false
		}
		r.Mode = ev.Mode
	case ActivityStep:
		r.stopThinking()
		ev.Activity = r.addActivity(ev.Activity)
	case Asked:
		if r.Stopped { // nobody will answer it
			return false
		}
		r.stopThinking()
		if r.questionID != nil {
			ev.Question.ID = r.questionID(ev.Question.ID)
		}
		q := ev.Question
		r.Parts = append(r.Parts, Part{Question: &q})
	case Finished:
		r.Facts = ev.Facts
		return true
	case Failed:
		r.Failure, r.Button, r.SignIn, r.Limit, r.Missing = ev.Text, ev.Button, ev.SignIn, ev.Limit, ev.Missing
		r.AccountGone = ev.AccountGone
		if ev.Facts.Engine != "" {
			r.Facts = ev.Facts
		}
		if r.Failure == "" {
			r.Failure = "The engine could not finish its reply."
		}
		return true
	}
	r.emit(ev)
	return false
}

func (r *run) stopThinking() {
	r.open = false
	if r.thinking {
		r.thinking = false
		r.emit(Event{Kind: Thinking})
	}
}

func (r *run) addThought(piece string) {
	if piece == "" {
		return
	}
	if !r.open {
		r.open = true
		r.thought.Reset()
		r.Parts = append(r.Parts, Part{})
	}
	r.thought.WriteString(piece)
	r.Parts[len(r.Parts)-1].Thought = r.thought.String()
}

// keptThoughts leaves of the thoughts what is saved.
func keptThoughts(parts []Part) []Part {
	parts = slices.DeleteFunc(parts, func(p Part) bool { return p.Thought != "" && thought.Keep(p.Thought) == "" })
	for n := range parts {
		parts[n].Thought = thought.Keep(parts[n].Thought)
	}
	return parts
}

func (r *run) addText(piece string) {
	if n := len(r.Parts); n == 0 || r.Parts[n-1].Text == "" {
		r.text.Reset()
		r.Parts = append(r.Parts, Part{})
	}
	r.text.WriteString(piece)
	r.Parts[len(r.Parts)-1].Text = r.text.String()
}

// takeBack takes a text away from the end of what the engine has said, because it writes it
// anew. A thought can stand after it. It reports false when the text is not there.
func (r *run) takeBack(text string) bool {
	for n := len(r.Parts) - 1; n >= 0; n-- {
		p := &r.Parts[n]
		if p.Text == "" {
			if p.Thought != "" {
				continue
			}
			return false
		}
		rest, is := strings.CutSuffix(p.Text, text)
		if text == "" || !is {
			return false
		}
		if rest == "" {
			r.Parts = slices.Delete(r.Parts, n, n+1)
		} else {
			p.Text = rest
		}
		// The next piece can go on in the last part.
		r.text.Reset()
		if last := len(r.Parts); last > 0 {
			r.text.WriteString(r.Parts[last-1].Text)
		}
		return true
	}
	return false
}

// addActivity adds an activity, or brings the same one up to date. Without an id
// it is the same when it has the same title and is not over. It returns the
// whole activity, since an update may come without the title.
func (r *run) addActivity(a Activity) Activity {
	if last := lastOf(a.Output); last != a.Output {
		a.Output, a.Cut = last, true
	}
	for _, p := range r.Parts {
		if p.Activity == nil || p.Activity.ID != a.ID {
			continue
		}
		if a.ID != "" || p.Activity.Title == a.Title && p.Activity.State == Started {
			if a.Title != "" {
				p.Activity.Title = a.Title
			}
			if a.Output != "" {
				p.Activity.Output, p.Activity.Cut = a.Output, a.Cut
			}
			if a.Change != "" {
				p.Activity.Change = a.Change
			}
			if a.Took != 0 {
				p.Activity.Took = a.Took
			}
			p.Activity.State, p.Activity.Declined = a.State, a.Declined
			return *p.Activity
		}
	}
	r.Parts = append(r.Parts, Part{Activity: &a})
	return a
}

func (r *run) breakOpenActivities() {
	for _, p := range r.Parts {
		if p.Activity != nil && p.Activity.State == Started {
			p.Activity.State = Broken
			r.emit(Event{Kind: ActivityStep, Activity: *p.Activity})
		}
	}
}

// outputKept is how many characters of an activity's output are kept.
const outputKept = 16_000

// lastOf keeps the end of an output, since a failure stands there, and begins it
// with a whole line where it can.
func lastOf(output string) string {
	if len(output) <= outputKept {
		return output
	}
	all := []rune(output)
	if len(all) <= outputKept {
		return output
	}
	output = string(all[len(all)-outputKept:])
	if _, rest, found := strings.Cut(output, "\n"); found && rest != "" {
		output = rest
	}
	return "…\n" + output
}
