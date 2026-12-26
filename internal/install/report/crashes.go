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
	return crash.Keep(r.Folder, crash.Build{Version: r.Version, Commit: r.Commit, Date: r.Date, GoVersion: runtime.Version()})
}

// Crashed looks for crashes of earlier runs and does what the user has chosen.
// It returns a question when the user has not chosen, an outcome when something
// was done that the user is to know, and neither when there is nothing to say.
func (r *Reporter) Crashed(ctx context.Context) (*Question, *Outcome) {
	if !filepath.IsAbs(r.Folder) {
		return nil, nil
	}
	r.looking.Lock()
	traces := crash.Left(r.Folder)
	if len(traces) == 0 {
		r.looking.Unlock()
		return nil, nil
	}
	choice, err := r.Choice()
	if err != nil {
		choice = ""
	}
	if choice != Never && choice != Always && send.Address(r.Address) != "" {
		q, o := r.ask(traces[0])
		r.looking.Unlock()
		return q, o
	}
	r.looking.Unlock()
	var last *Outcome
	for _, t := range traces {
		file, err := t.Claim()
		if err != nil {
			continue
		}
		o := Outcome{}
		if choice == Never {
			o.Sentence = retire(t)
		} else if body, err := crash.Body(newID(), t); err == nil {
			o = r.deliverCrash(ctx, t, body)
			o.Sentence = "Marshal ended unexpectedly last time. " + o.Sentence
		}
		file.Close()
		if o.Sentence != "" {
			last = &o
		}
	}
	return nil, last
}

func retire(t crash.Trace) string {
	if err := t.Retire(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "Marshal could not remove the crash trace."
	}
	return ""
}

// Keep a complete local report throughout delivery. A failed save leaves
// the trace available for another attempt.
func (r *Reporter) deliverCrash(ctx context.Context, t crash.Trace, body []byte) Outcome {
	file, err := send.Write(r.Folder, body)
	if err != nil {
		return Outcome{Sentence: "Marshal could not save the report. The crash trace is still here."}
	}
	address := send.Address(r.Address)
	o := Outcome{File: file}
	switch {
	case address == "":
		o.Sentence = "Sending is switched off. The report is in " + file + "."
	case send.Post(ctx, address, "/v1/crash-reports", body) != nil:
		o.Sentence = "The report could not be sent. It is in " + file + "."
	default:
		o.Sent = true
		o.Sentence = "The report was sent. Thank you."
		if err := os.Remove(file); err == nil || errors.Is(err, os.ErrNotExist) {
			o.File = ""
		} else {
			o.Sentence += " A copy remains in " + file + "."
		}
	}
	if warning := retire(t); warning != "" {
		o.Sentence += " " + warning
	}
	r.remember(crashed, o)
	return o
}

func (r *Reporter) ask(t crash.Trace) (*Question, *Outcome) {
	id := ""
	for _, p := range r.crashes { // two windows get the same question
		if p.trace.File == t.File {
			id = p.id
		}
	}
	if id == "" {
		id = newID()
		body, err := crash.Body(id, t)
		if err != nil {
			return nil, nil
		}
		r.crashes = append(r.crashes, pending{id: id, trace: t, body: body})
	}
	build := strings.TrimSpace(t.Version + " " + t.Commit + " " + t.Date)
	system := runtime.GOOS + "/" + runtime.GOARCH
	if t.GoVersion != "" {
		system += ", " + t.GoVersion
	}
	where := strings.Join(t.Stack, "\n")
	if where == "" {
		where = "not known"
	}
	return &Question{ID: id, Fields: []Field{
		{"Kind of failure", t.Class},
		{"Where in Marshal", where},
		{"Marshal", build},
		{"System", system},
		{"Time", t.Time.UTC().Truncate(time.Minute).Format("2006-01-02 15:04 UTC")},
	}}, nil
}

// Answer carries out the user's answer to a Question.
func (r *Reporter) Answer(ctx context.Context, id, choice string) Outcome {
	if choice != Once && choice != Always && choice != Never {
		return Outcome{Sentence: "This answer is not one of the choices."}
	}
	r.looking.Lock()
	var found *pending
	for i, p := range r.crashes {
		if p.id == id {
			found = &p
			r.crashes = append(r.crashes[:i:i], r.crashes[i+1:]...)
			break
		}
	}
	if found == nil {
		r.looking.Unlock()
		return Outcome{Sentence: "This question was already answered."}
	}
	file, err := found.trace.Claim()
	r.looking.Unlock()
	// The choice is kept first: it holds also when the crash itself is settled.
	forgot := ""
	if choice != Once && r.KeepChoice(choice) != nil {
		forgot = " Your choice could not be saved, so Marshal will ask again."
	}
	if errors.Is(err, os.ErrNotExist) {
		return Outcome{Sentence: "This crash was already dealt with." + forgot}
	}
	if err != nil {
		return Outcome{Sentence: "Marshal could not take the crash trace for reporting." + forgot}
	}
	defer file.Close()
	if choice == Never {
		if warning := retire(found.trace); warning != "" {
			forgot = " " + warning + forgot
		}
		return Outcome{Sentence: "Nothing was sent." + forgot}
	}
	r.Settled()
	o := r.deliverCrash(ctx, found.trace, found.body)
	o.Sentence += forgot
	return o
}
