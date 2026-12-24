package work

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// patience is how long an engine may take to end its reply after a stop, and how
// long a reader may take for one event after it.
const patience = 5 * time.Second

// job is one plan, build or review that runs. It keeps its events, so it never
// waits for a reader, and a run can be watched again from its start.
type job struct {
	id     string
	cancel context.CancelFunc

	mu      sync.Mutex
	events  []Event
	ended   bool
	grown   chan struct{} // closed and replaced when events or ended change
	session Session       // nil when none is open
}

func newID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// start runs do as a job and returns its stream. What do returns is the last
// event. Ending ctx stops the job. keep keeps its events for Watch after its end.
func (h *Head) start(ctx context.Context, keep bool, do func(context.Context, *job) Event) <-chan Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return refuse("Marshal is closing.")
	}
	inner, cancel := context.WithCancel(ctx)
	j := &job{id: newID(), cancel: cancel, grown: make(chan struct{})}
	h.jobs[j.id] = j
	h.wait.Add(1)
	go func() {
		defer h.wait.Done()
		defer cancel()
		j.end(do(inner, j))
		if !keep {
			h.mu.Lock()
			delete(h.jobs, j.id)
			h.mu.Unlock()
		}
	}()
	return j.watch(ctx, true)
}

// refuse is the stream of something that could not start.
func refuse(sentence string) <-chan Event {
	out := make(chan Event, 1)
	out <- Event{Kind: Failed, Text: sentence}
	close(out)
	return out
}

func (j *job) tell(e Event) { j.add(e, false) }
func (j *job) end(e Event)  { j.add(e, true) }

func (j *job) add(e Event, last bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.ended {
		return // nothing comes after the last event
	}
	e.Job = j.id
	j.events = append(j.events, e)
	j.ended = last
	close(j.grown)
	j.grown = make(chan struct{})
}

func (j *job) step(id, title string, state ActivityState) {
	j.tell(Event{Kind: ActivityStep, Activity: Activity{ID: "marshal-" + id, Title: title, State: state}})
}

// watch streams the events from the first one on. When ctx ends, the stream ends
// at once, or, toEnd, still brings what is left to a reader who reads.
func (j *job) watch(ctx context.Context, toEnd bool) <-chan Event {
	out := make(chan Event)
	go func() {
		defer close(out)
		for sent := 0; ; {
			j.mu.Lock()
			fresh, ended, grown := j.events[sent:], j.ended, j.grown
			j.mu.Unlock()
			for _, e := range fresh {
				select {
				case out <- e:
				case <-ctx.Done():
					if !toEnd {
						return
					}
					select {
					case out <- e:
					case <-time.After(patience):
						return
					}
				}
			}
			sent += len(fresh)
			if ended {
				return
			}
			if toEnd {
				<-grown
				continue
			}
			select {
			case <-grown:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

func (h *Head) job(id string) *job {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.jobs[id]
}

// Stop ends one plan, build or review. It returns at once; the stream ends with
// Finished and Stopped. What a worker made so far is kept in its branch.
func (h *Head) Stop(jobID string) {
	if j := h.job(jobID); j != nil {
		j.cancel()
	}
}

// Answer passes the clicked choice of a question on. The text of an error is a
// sentence for the user.
func (h *Head) Answer(jobID, question, choice string) error {
	j := h.job(jobID)
	if j == nil {
		return errors.New("This question is not open any more.")
	}
	j.mu.Lock()
	s := j.session
	j.mu.Unlock()
	if s == nil {
		return errors.New("This question is not open any more.")
	}
	return h.needs.Engine.Answer(s, question, choice)
}

// settled fills in what an order leaves open, from Needs.Start. A model belongs
// to its engine and an effort to its model, so they are taken only together.
func (h *Head) settled(c EngineChoice) (EngineChoice, error) {
	if h.needs.Start != nil && (c.Engine == "" || c.Model == "" || c.Effort == "") {
		start := h.needs.Start()
		c.Engine = cmp.Or(c.Engine, start.Engine)
		if c.Engine == start.Engine {
			c.Model = cmp.Or(c.Model, start.Model)
			if c.Model == start.Model {
				c.Effort = cmp.Or(c.Effort, start.Effort)
			}
		}
	}
	if c.Engine == "" {
		return c, errors.New("No engine is chosen for this work yet.")
	}
	return c, nil
}

// open opens a session. What the engine says until it is open goes to the reader.
func (h *Head) open(ctx context.Context, j *job, folder string, choice EngineChoice) (Session, error) {
	if h.needs.Engine.OpenTelling == nil {
		return h.needs.Engine.Open(ctx, folder, choice)
	}
	var mu sync.Mutex
	opened := false
	defer func() { mu.Lock(); opened = true; mu.Unlock() }()
	return h.needs.Engine.OpenTelling(ctx, folder, choice, func(line string) {
		mu.Lock()
		defer mu.Unlock()
		if line != "" && !opened { // a late line would stand in the reply
			j.tell(Event{Kind: Progress, Text: line})
		}
	})
}

// converse opens a new session in folder, sends one message, passes the reply
// on, and closes the session. It returns the whole text and the last event,
// which it does not pass on.
func (h *Head) converse(ctx context.Context, j *job, folder string, choice EngineChoice, m Message) (string, Event) {
	stopped := Event{Kind: Finished, Stopped: true, Facts: Facts{Engine: choice.Engine, Model: choice.Model}}
	if ctx.Err() != nil {
		return "", stopped
	}
	s, err := h.open(ctx, j, folder, choice)
	if err != nil {
		if ctx.Err() != nil {
			return "", stopped
		}
		last := Event{Kind: Failed, Text: err.Error()}
		var failure *Failure
		if errors.As(err, &failure) {
			last.Button = failure.Button
		}
		return "", last
	}
	j.mu.Lock()
	j.session = s
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.session = nil
		j.mu.Unlock()
		h.needs.Engine.Close(s)
	}()

	// The engine is first asked to stop, and cut off only when it does not.
	sending, cut := context.WithCancel(context.WithoutCancel(ctx))
	defer cut()
	stream := h.needs.Engine.Send(sending, s, m)
	var text strings.Builder
	apart := false // something else came since the last piece of text
	stop, late := ctx.Done(), (<-chan time.Time)(nil)
	for {
		select {
		case <-stop:
			stop, late = nil, time.After(patience)
			go h.needs.Engine.Cancel(s)
		case <-late:
			return text.String(), stopped
		case e, open := <-stream:
			switch {
			case ctx.Err() != nil && (!open || e.Kind == Finished || e.Kind == Failed):
				if open && e.Facts.Engine != "" {
					stopped.Facts = e.Facts
				}
				return text.String(), stopped
			case !open:
				return text.String(), Event{Kind: Failed, Text: "The engine ended before its answer was complete."}
			case e.Kind == Finished || e.Kind == Failed:
				return text.String(), e
			case e.Kind == TextPiece:
				if apart && text.Len() > 0 {
					text.WriteString("\n")
				}
				text.WriteString(e.Text)
				apart = false
			default:
				apart = true
			}
			j.tell(e)
		}
	}
}
