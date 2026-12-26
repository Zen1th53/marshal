package report

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/install/report/crash"
	"github.com/Zen1th53/marshal/internal/install/report/send"
)

// The three answers to the question after a crash. Always and Never are kept.
const (
	Once   = "once"
	Always = "always"
	Never  = "never"
)

// crashed is what the list of earlier reports calls the report of a crash.
const crashed = "Marshal ended unexpectedly"

// Question asks whether the report of a crash may be sent.
type Question struct {
	ID     string
	Fields []Field // all that the report holds
}

type pending struct {
	id    string
	trace crash.Trace
	body  []byte
}

// Watch keeps the trace of a crash of this program for the next start.
func (r *Reporter) Watch() (stop func(), err error) {
	if !filepath.IsAbs(r.Folder) {
		return nil, errors.New("there is no folder for the traces of crashes")
	}
	return crash.Keep(r.Folder)
}

// Crashed looks for crashes of earlier runs and does what the user has chosen.
// It returns a question when the user has not chosen, an outcome when something
// was done that the user is to know, and neither when there is nothing to say.
func (r *Reporter) Crashed(ctx context.Context) (*Question, *Outcome) {
	if !filepath.IsAbs(r.Folder) {
		return nil, nil
	}
	traces := r.left()
	if len(traces) == 0 {
		return nil, nil
	}
	choice, err := r.Choice()
	if err != nil {
		choice = "" // then the user is asked
	}
	if choice == Never {
		for _, t := range traces {
			os.Remove(t.File)
		}
		return nil, nil
	}
	if choice != Always && send.Address(r.Address) != "" {
		return r.ask(traces[0])
	}
	var last *Outcome
	for _, t := range traces {
		_, body, err := r.body(t)
		if err != nil || os.Remove(t.File) != nil {
			continue // another Marshal has just taken it
		}
		o := r.deliver(ctx, "/v1/crash-reports", body, crashed)
		o.Sentence = "Marshal ended unexpectedly last time. " + o.Sentence
		last = &o
	}
	return nil, last
}

// left returns the crashes of earlier runs, each kind once. A trace that is being
// read counts as one in use, so two windows look one after the other.
func (r *Reporter) left() []crash.Trace {
	r.looking.Lock()
	defer r.looking.Unlock()
	var traces []crash.Trace
	seen := map[string]bool{}
	for _, t := range crash.Left(r.Folder) {
		if seen[t.Signature()] {
			os.Remove(t.File) // the same crash again; the newest one is enough
			continue
		}
		seen[t.Signature()] = true
		traces = append(traces, t)
	}
	return traces
}

func (r *Reporter) body(t crash.Trace) (id string, body []byte, err error) {
	id = newID()
	body, err = crash.Body(id, r.Version, r.Commit, r.Date, t)
	return id, body, err
}

func (r *Reporter) ask(t crash.Trace) (*Question, *Outcome) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := ""
	for _, p := range r.crashes { // two windows get the same question
		if p.trace.File == t.File {
			id = p.id
		}
	}
	if id == "" {
		var body []byte
		var err error
		if id, body, err = r.body(t); err != nil {
			return nil, nil
		}
		r.crashes = append(r.crashes, pending{id: id, trace: t, body: body})
	}
	build := strings.TrimSpace(r.Version + " " + r.Commit + " " + r.Date)
	where := strings.Join(t.Stack, "\n")
	if where == "" {
		where = "not known"
	}
	return &Question{ID: id, Fields: []Field{
		{"Kind of failure", t.Class},
		{"Where in Marshal", where},
		{"Marshal", build},
		{"System", runtime.GOOS + "/" + runtime.GOARCH + ", " + runtime.Version()},
		{"Time", t.Time.UTC().Truncate(time.Minute).Format("2006-01-02 15:04 UTC")},
	}}, nil
}

// Answer carries out the user's answer to a Question.
func (r *Reporter) Answer(ctx context.Context, id, choice string) Outcome {
	if choice != Once && choice != Always && choice != Never {
		return Outcome{Sentence: "This answer is not one of the choices."}
	}
	r.mu.Lock()
	var found *pending
	for i, p := range r.crashes {
		if p.id == id {
			found = &p
			r.crashes = append(r.crashes[:i:i], r.crashes[i+1:]...)
			break
		}
	}
	r.mu.Unlock()
	if found == nil {
		return Outcome{Sentence: "This question was already answered."}
	}
	// The choice is kept first: it holds also when the crash itself is settled.
	forgot := ""
	if choice != Once && r.KeepChoice(choice) != nil {
		forgot = " Your choice could not be saved, so Marshal will ask again."
	}
	// Whoever removes the trace sends it, also among several programs.
	if os.Remove(found.trace.File) != nil {
		return Outcome{Sentence: "This crash was already dealt with." + forgot}
	}
	if choice == Never {
		return Outcome{Sentence: "Nothing was sent." + forgot}
	}
	r.Settled() // sending can take a while, and the question is gone already
	o := r.deliver(ctx, "/v1/crash-reports", found.body, crashed)
	o.Sentence += forgot
	return o
}
