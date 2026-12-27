package report

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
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
	address string
	id      string
	trace   crash.Trace
	body    []byte
}

// Watch keeps the trace of a crash of this program for the next start.
func (r *Reporter) Watch() (stop func(), err error) {
	if !filepath.IsAbs(r.Folder) {
		return nil, errors.New("Marshal has no folder for crash traces.")
	}
	stop, err = crash.Keep(r.Folder, crash.Build{Version: r.Version, Commit: r.Commit, Date: r.Date, GoVersion: runtime.Version()})
	if err != nil {
		return nil, errors.New("Marshal could not start recording crash traces.")
	}
	return stop, nil
}

// Crashed looks for crashes of earlier runs and does what the user has chosen.
// It returns a question when the user has not chosen, an outcome when something
// was done that the user is to know, and neither when there is nothing to say.
func (r *Reporter) Crashed(ctx context.Context) (*Question, *Outcome) {
	if !filepath.IsAbs(r.Folder) {
		return nil, nil
	}
	r.looking.Lock()
	traces, damaged := crash.Left(r.Folder)
	var last *Outcome
	if damaged {
		last = &Outcome{Sentence: "Marshal could not read a crash trace and left it unchanged."}
	}
	if len(traces) == 0 {
		r.looking.Unlock()
		return nil, last
	}
	choice, err := r.choice()
	if err != nil || choice != "" && choice != "ask" && choice != Always && choice != Never {
		r.looking.Unlock()
		return nil, &Outcome{Sentence: "Marshal could not read your crash reporting preference. Nothing was sent."}
	}
	address := send.Address(r.Address)
	if choice != Never && choice != Always && address != "" {
		q, o := r.ask(traces[0], address)
		r.looking.Unlock()
		return q, o
	}
	r.looking.Unlock()
	for _, t := range traces {
		if ctx.Err() != nil {
			break
		}
		file, err := t.Claim()
		if err != nil {
			continue
		}
		current, readErr := r.choice()
		if readErr != nil || current != choice {
			file.Close()
			break
		}
		o := Outcome{}
		if choice == Never {
			o.Sentence = retire(t)
		} else if body, err := crash.Body(crashID(t), t); err == nil {
			o = r.deliverCrash(ctx, t, body, address)
			o.Sentence = "Marshal ended unexpectedly. " + o.Sentence
		}
		file.Close()
		if o.Sentence != "" {
			last = &o
		}
	}
	return nil, last
}

// Keep the delivery identifier stable if the process stops after acceptance
// but before retirement. Each consent question has its own independent ID.
func crashID(t crash.Trace) string {
	sum := sha256.Sum256([]byte(filepath.Base(t.File) + "|" + t.Time.UTC().Format(time.RFC3339Nano) + "|" + t.Signature()))
	return "MR-" + base32.StdEncoding.EncodeToString(sum[:5])
}

func retire(t crash.Trace) string {
	if err := t.Retire(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "Marshal could not remove the crash trace."
	}
	return ""
}

// Keep a complete local report throughout delivery. A failed save leaves
// the trace available for another attempt.
func (r *Reporter) deliverCrash(ctx context.Context, t crash.Trace, body []byte, preview string) Outcome {
	file, err := send.Write(r.Folder, body)
	if err != nil {
		return Outcome{Sentence: "Marshal could not save the report. The crash trace is still here."}
	}
	address := send.Address(r.Address)
	o := Outcome{File: file}
	switch {
	case address == "" || address != preview:
		o.Sentence = "Marshal kept this report offline. The report is in " + file + "."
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
	r.remember(crashed, &o)
	return o
}

func (r *Reporter) ask(t crash.Trace, address string) (*Question, *Outcome) {
	if r.question == nil || !r.question.trace.Same(t) || r.question.address != address {
		body, err := crash.Body(crashID(t), t)
		if err != nil {
			return nil, &Outcome{Sentence: "Marshal could not prepare the crash report."}
		}
		r.question = &pending{address: address, id: newID(), trace: t, body: body}
	}
	id := r.question.id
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
	found := r.question
	if found == nil || found.id != id {
		r.looking.Unlock()
		return Outcome{Sentence: "This crash question is no longer open."}
	}
	r.question = nil
	file, forgot, err := r.claim(*found, choice)
	r.looking.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return Outcome{Sentence: "This crash trace is no longer available." + forgot}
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
	if r.Settled != nil {
		r.Settled()
	}
	o := r.deliverCrash(ctx, found.trace, found.body, found.address)
	o.Sentence += forgot
	return o
}

// Several heads may share the same preference callbacks.
var preference sync.Mutex

func (r *Reporter) choice() (string, error) {
	if r.Choice == nil {
		return "", nil
	}
	preference.Lock()
	defer preference.Unlock()
	return r.Choice()
}

// Serialize the preference check and change across windows and processes.
// Release the directory before delivery so that other windows can refresh.
func (r *Reporter) claim(p pending, choice string) (*os.File, string, error) {
	dir, err := os.Open(filepath.Dir(p.trace.File))
	if err != nil {
		return nil, "", err
	}
	defer dir.Close()
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return nil, "", err
	}
	current, err := r.choice()
	if err != nil || current != "" && current != "ask" {
		return nil, "", os.ErrInvalid
	}
	file, err := p.trace.Claim()
	if err != nil && (choice != Never || !errors.Is(err, os.ErrNotExist)) {
		return nil, "", err
	}
	warning := ""
	preference.Lock()
	defer preference.Unlock()
	if choice == Always && p.address != send.Address(r.Address) {
		return file, " Marshal did not save automatic sending because the destination changed.", err
	}
	if choice != Once && (r.KeepChoice == nil || r.KeepChoice(choice) != nil) {
		warning = " Marshal could not save your choice."
	}
	return file, warning, err
}
