package acpworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

// Question is one call that needs an answer in a fixed form. Nobody sits at it:
// whatever asks for a permission is refused.
type Question struct {
	// Claude are the settings of a call to Claude Code. The settings of one to
	// Codex are in Adapter.Codex, whose brief is not read.
	Claude acp.ClaudeOptions
	Dir    string
	Env    []string
	// Session is the provider's own session to go on with, or empty.
	Session string
	Prompt  string
	// Check says what is wrong with an answer. The agent is told it in the same
	// session and answers again, Tries times in all.
	Check func(answer string) error
	Tries int
	// Runner starts the adapter; nil is a process of its own.
	Runner chattransport.Runner
	// Opened is called when the session is open. May be nil.
	Opened func()
}

// NotOpenedError: the adapter opened no session, so nothing was asked.
type NotOpenedError struct {
	Cause error
	// NotAdapter: the cause is not the version of the adapter.
	NotAdapter bool
}

func (e *NotOpenedError) Error() string { return e.Cause.Error() }
func (e *NotOpenedError) Unwrap() error { return e.Cause }

// AdapterEndedDuring reports that the adapter ended while it worked.
func AdapterEndedDuring(err error) bool { return errors.Is(err, errAdapterEnded) }

// WrongFormError: no answer had the right form.
type WrongFormError struct {
	Cause error
	Tries int
}

func (e *WrongFormError) Error() string {
	return fmt.Sprintf("%v (asked %d times)", e.Cause, e.Tries)
}
func (e *WrongFormError) Unwrap() error { return e.Cause }

// Ask asks and returns the answer, together with the record that the provider's
// command line would have printed for it. The record is there after an error too,
// as far as it came. The end of ctx ends the adapter.
func (a Adapter) Ask(ctx context.Context, q Question) (record []byte, answer string, err error) {
	if q.Runner == nil {
		q.Runner = chattransport.ExecRunner{}
	}
	ask := a.askClaude
	if a.Codex != nil {
		ask = a.askCodex
	}
	record, answer, err = ask(ctx, q)
	if err != nil && ctx.Err() != nil {
		err = errors.Join(context.Cause(ctx), err)
	}
	return record, answer, err
}

// openFor opens the session of a question, and ends it when ctx ends.
func (a Adapter) openFor(ctx context.Context, d chattransport.SessionDriver, q Question, choices ...chattransport.Choice) (release func(), err error) {
	if err := a.open(ctx, d, chattransport.Session{Dir: q.Dir, Env: q.Env, SessionID: q.Session}, choices...); err != nil {
		return nil, notOpened(err)
	}
	if q.Opened != nil {
		q.Opened()
	}
	stop := context.AfterFunc(ctx, func() { _ = d.Close() })
	return func() { stop() }, nil
}

func notOpened(err error) error {
	return &NotOpenedError{Cause: err, NotAdapter: errors.Is(err, acp.ErrSignIn) || errors.Is(err, acp.ErrSessionGone) ||
		errors.Is(err, chattransport.ErrNotOffered) || errors.Is(err, acp.ErrNotOwnersMode)}
}

// rounds asks until an answer has the right form. A failure of the call itself
// is never asked again.
func (q Question) rounds(ask func(turn, text string) (string, error)) (answer string, err error) {
	text, tries := q.Prompt, max(q.Tries, 1)
	for n := 1; ; n++ {
		if answer, err = ask("answer-"+strconv.Itoa(n), text); err != nil || q.Check == nil {
			return answer, err
		}
		wrong := q.Check(answer)
		if wrong == nil {
			return answer, nil
		}
		if n == tries {
			return answer, &WrongFormError{Cause: wrong, Tries: n}
		}
		text = "Marshal could not use your last answer: " + chattransport.OneLine(wrong.Error(), 1000) +
			"\nAnswer again with the same content in the form that was asked for: exactly one bare JSON object that matches the schema, without Markdown fences and without any other text."
	}
}

func (a Adapter) askClaude(ctx context.Context, q Question) (_ []byte, answer string, err error) {
	o := q.Claude
	o.Unattended, o.Version = true, a.Marshal
	record := &claudeRecord{news: make(chan struct{}, 1)}
	record.out = io.Discard
	tap := &tap{Runner: q.Runner, read: record.line}
	d, err := acp.NewClaude(o, chattransport.DriverOptions{Runner: tap})
	if err != nil {
		return nil, "", &NotOpenedError{Cause: err, NotAdapter: true}
	}
	release, err := a.openFor(ctx, d, q)
	if err != nil {
		return nil, "", err
	}
	record.open()
	answer, err = q.rounds(func(turn, text string) (string, error) {
		if err := claudeWork(d, turn, text, record); err != nil {
			return "", err
		}
		var result struct {
			Text  string `json:"result"`
			Error bool   `json:"is_error"`
		}
		if err := json.Unmarshal(record.result(), &result); err != nil {
			return "", errors.New("Claude Code ended the turn without a result")
		}
		if result.Error {
			return "", errors.New(chattransport.OneLine(result.Text, 600))
		}
		return result.Text, nil
	})
	release()
	_ = d.Close()
	tap.end()
	return record.result(), answer, err
}

func (a Adapter) askCodex(ctx context.Context, q Question) (_ []byte, answer string, err error) {
	record := &codexRecord{tools: map[string]*codexCall{}}
	var out bytes.Buffer
	record.out = &out
	record.session = q.Session // the reply to a session that goes on does not name it
	tap := &tap{Runner: q.Runner, read: record.line}
	d, err := acp.NewCodex(acp.CodexOptions{Version: a.Marshal, Mode: a.Codex.Mode, Folders: a.Codex.Folders}, chattransport.DriverOptions{Runner: tap})
	if err != nil {
		return nil, "", &NotOpenedError{Cause: err, NotAdapter: true}
	}
	release, err := a.openFor(ctx, d, q, a.Codex.choices()...)
	if err != nil {
		return nil, "", err
	}
	if q.Session != "" {
		// Whatever was repeated of the session is not of this call.
		record.replayed()
		record.mu.Lock()
		record.held = nil
		record.mu.Unlock()
		record.event("thread.started", map[string]any{"thread_id": q.Session})
	}
	record.open()
	record.event("turn.started", nil)
	answer, err = q.rounds(func(turn, text string) (string, error) {
		record.replayed()
		if err := record.work(d, turn, text); err != nil {
			return "", err
		}
		return record.lastText(), nil
	})
	release()
	_ = d.Close()
	tap.end()
	record.text()
	var wrong *WrongFormError
	if err != nil && !errors.As(err, &wrong) {
		record.event("turn.failed", map[string]any{"error": map[string]string{"message": err.Error()}})
	} else {
		record.event("turn.completed", map[string]any{"usage": record.used})
	}
	return bytes.TrimSpace(out.Bytes()), answer, err
}

// choices are the model and the level of the call.
func (c *Codex) choices() (choices []chattransport.Choice) {
	if c.Model != "" {
		choices = append(choices, chattransport.Choice{Option: chattransport.OptionModel, Value: c.Model})
	}
	if c.Level != "" {
		choices = append(choices, chattransport.Choice{Option: chattransport.OptionLevel, Value: c.Level})
	}
	return choices
}

// replayed forgets the texts so far, so that no older one passes for the answer.
func (r *codexRecord) replayed() {
	r.said.Lock()
	defer r.said.Unlock()
	r.textLocked()
	r.last = ""
}

// lastText ends the open message and returns the newest one.
func (r *codexRecord) lastText() string {
	r.said.Lock()
	defer r.said.Unlock()
	r.textLocked()
	return strings.TrimSpace(r.last)
}

// result is Claude Code's newest result message, or nil.
func (r *claudeRecord) result() []byte {
	r.state.Lock()
	defer r.state.Unlock()
	return r.answer
}
