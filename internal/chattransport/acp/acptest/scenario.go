// Package acptest is a stand-in for the two adapters that put Claude Code and
// Codex behind the Agent Client Protocol. It needs no network and no sign-in,
// and a small file tells it what to do. README.md describes that file.
//
// The answers are written after the published source of claude-agent-acp
// 0.119.2 and codex-acp 2.17.0, not recorded. A test with the stand-in shows
// what Marshal does with an answer. It never shows that an adapter gives it.
//
// No production file may import it. It does not import package acp, so the
// tests inside that package can use it too.
package acptest

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// The faces are the adapters that the stand-in can be.
const (
	Claude = "claude"
	Codex  = "codex"
)

// Duration is written as text, such as "1.5s".
type Duration time.Duration

func (d *Duration) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return errors.New(`a time is written as text, such as "2s"`)
	}
	parsed, err := time.ParseDuration(text)
	if err != nil || parsed < 0 {
		return fmt.Errorf("%q is not a time", text)
	}
	*d = Duration(parsed)
	return nil
}

// Scenario is what one version of an adapter does.
type Scenario struct {
	// About says in a sentence what the scenario is for.
	About string `json:"about"`
	// Protocol is the version the greeting names; 1 when left out.
	Protocol int `json:"protocol"`
	// Without takes abilities out of the greeting: load, resume, fork,
	// folders, steering, quota, pictures, files. Their requests are refused.
	Without []string `json:"without"`
	// On changes the answer to a request, by its method.
	On map[string]Reaction `json:"on"`
	// Noise is a line that is not part of the protocol, before the greeting.
	Noise string `json:"noise"`
	// Pace is the pause between two pieces of a text.
	Pace Duration `json:"pace"`

	Account Account `json:"account"`
	Quota   *Quota  `json:"quota"`
	// Homes are the accounts of other Codex homes, by the last part of
	// CODEX_HOME.
	Homes map[string]Home `json:"homes"`

	// Model is the model of a session for which none was chosen.
	Model string `json:"model"`
	Mode  Mode   `json:"mode"`

	// DeafToCancel keeps a turn running after session/cancel.
	DeafToCancel bool `json:"deaf_to_cancel"`
	// Steer "late" answers an addition as if the turn had just ended.
	Steer string `json:"steer"`
	// Child is the vendor's program below the adapter: "" for none, "tidy"
	// for one that ends when its input closes, "stubborn" for one that does
	// not. Only the program for boxes starts it.
	Child string `json:"child"`
	// Stubborn keeps the adapter itself running after its input closed.
	Stubborn bool `json:"stubborn"`

	// Turns are played in order in each process. A later message gets a short
	// answer that repeats it.
	Turns []Turn `json:"turns"`
}

// Reaction replaces the usual answer to a request.
type Reaction struct {
	Wait   Duration `json:"wait"`   // before anything else
	Silent bool     `json:"silent"` // never answers
	Crash  string   `json:"crash"`  // ends the process with this error line
	Error  *Error   `json:"error"`
	// Times limits it to the first requests, counted over all processes that
	// share a Store. 0 means always.
	Times int `json:"times"`
}

// Error is a refusal in the protocol.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Account is who is signed in.
type Account struct {
	SignedOut bool   `json:"signed_out"`
	Email     string `json:"email"`
	Plan      string `json:"plan"`
}

// Quota is what is left of the plan. A part that is left out is not reported.
type Quota struct {
	FiveHour *Window `json:"five_hour"`
	Week     *Window `json:"week"`
}

// Window is one limit.
type Window struct {
	Used     float64  `json:"used"`      // percent
	ResetsIn Duration `json:"resets_in"` // 0 when the time is not known
}

// Home is the account of another Codex home.
type Home struct {
	Account Account `json:"account"`
	Quota   *Quota  `json:"quota"`
}

// Mode is how the agent treats the permission mode.
type Mode struct {
	Start    string `json:"start"`     // of a new session for which none was asked
	OnResume string `json:"on_resume"` // the mode a continued session is in, whatever was asked
	Stuck    bool   `json:"stuck"`     // takes a choice and keeps its own
}

// Turn is what happens after one message.
type Turn struct {
	Steps []Step `json:"steps"`
	Usage *Usage `json:"usage"`
	// After is what the agent does by itself once the turn was answered.
	After []Step `json:"after"`
}

// Usage are the tokens of a turn.
type Usage struct {
	None       bool  `json:"none"` // the reply says nothing about tokens
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Context    int64 `json:"context"` // tokens in the context window
	Window     int64 `json:"window"`
}

// Step is one thing the agent does. Exactly one field is set.
type Step struct {
	// Say and Think are texts. {prompt}, {model}, {level}, {mode}, {home} and
	// {added} stand for what the session has now.
	Say   string `json:"say"`
	Think string `json:"think"`

	Tool     *Tool     `json:"tool"`
	Question *Question `json:"question"`
	Helper   *Helper   `json:"helper"`
	Plan     []Task    `json:"plan"`
	Title    string    `json:"title"`
	Mode     string    `json:"mode"` // the agent goes to another mode by itself

	Quota   *Quota   `json:"quota"`
	Account *Account `json:"account"`

	Wait Duration `json:"wait"`
	Hold bool     `json:"hold"` // until an addition arrives or the turn is cancelled

	Limit *Limit `json:"limit"` // ends the turn: the plan is used up
	Error *Error `json:"error"` // ends the turn
	Stop  string `json:"stop"`  // ends the turn with this reason
	Crash string `json:"crash"` // ends the process with this error line

	// Send is a message of any form. "{session}" as a whole value is the ID of
	// the session. With an id it is a request, whose answer is waited for.
	Send map[string]any `json:"send"`
}

// Tool is one tool call.
type Tool struct {
	Name   string         `json:"name"`
	Server string         `json:"server"` // the MCP server it belongs to
	Input  map[string]any `json:"input"`
	Output string         `json:"output"`
	Ask    bool           `json:"ask"`   // waits for a permission
	Fails  bool           `json:"fails"` // ends with an error
	Crash  string         `json:"crash"` // ends the process while the permission is waited for
}

// Question is a form with one question.
type Question struct {
	Header   string   `json:"header"`
	Text     string   `json:"text"`
	Options  []string `json:"options"`
	Multiple bool     `json:"multiple"` // only Claude Code asks such ones
}

// Helper is a sub-agent with steps of its own.
type Helper struct {
	Title string `json:"title"`
	Steps []Step `json:"steps"`
}

// Task is one line of the agent's plan.
type Task struct {
	Text  string `json:"text"`
	State string `json:"state"` // pending, in_progress, completed
}

// Limit is a used-up limit.
type Limit struct {
	Week     bool     `json:"week"`      // the weekly one, not the five-hour one
	ResetsIn Duration `json:"resets_in"` // 0: the refusal names no time
}

//go:embed scenarios/*.json
var files embed.FS

// Names lists the scenarios that come with the stand-in.
func Names() []string {
	entries, err := files.ReadDir("scenarios")
	if err != nil {
		panic(err) // they are part of the program
	}
	var names []string
	for _, e := range entries {
		names = append(names, strings.TrimSuffix(e.Name(), ".json"))
	}
	return names
}

// Source is the text of a scenario that comes with the stand-in.
func Source(name string) ([]byte, error) {
	raw, err := files.ReadFile("scenarios/" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("no scenario is named %q; there are: %s", name, strings.Join(Names(), ", "))
	}
	return raw, nil
}

// Named reads a scenario that comes with the stand-in.
func Named(name string) (Scenario, error) {
	raw, err := Source(name)
	if err != nil {
		return Scenario{}, err
	}
	s, err := Read(raw)
	if err != nil {
		err = fmt.Errorf("%s: %w", name, err)
	}
	return s, err
}

// Read reads the text of a scenario. A word it does not know is an error, so
// that a slip of the pen does not become a proof.
func Read(raw []byte) (Scenario, error) {
	var s Scenario
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return s, fmt.Errorf("unreadable scenario: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return s, errors.New("unreadable scenario: more text after its end")
	}
	return s, s.check()
}

func oneOf(what, value string, allowed ...string) error {
	if value == "" || slices.Contains(allowed, value) {
		return nil
	}
	return fmt.Errorf("%s: %q is not one of %s", what, value, strings.Join(allowed, ", "))
}

func (s Scenario) check() error {
	errs := []error{oneOf("steer", s.Steer, "late"), oneOf("child", s.Child, "tidy", "stubborn")}
	for _, name := range s.Without {
		errs = append(errs, oneOf("without", name, "load", "resume", "fork", "folders", "steering", "quota", "pictures", "files"))
	}
	for i, turn := range s.Turns {
		if err := checkSteps(turn.Steps); err != nil {
			errs = append(errs, fmt.Errorf("turn %d, %w", i+1, err))
		}
	}
	return errors.Join(errs...)
}

func checkSteps(steps []Step) error {
	for i, step := range steps {
		raw, err := json.Marshal(step)
		if err != nil {
			return err
		}
		var set, empty map[string]json.RawMessage
		_ = json.Unmarshal(raw, &set)
		zero, _ := json.Marshal(Step{})
		_ = json.Unmarshal(zero, &empty)
		var used []string
		for name, value := range set {
			if !bytes.Equal(value, empty[name]) {
				used = append(used, name)
			}
		}
		if len(used) != 1 {
			slices.Sort(used)
			return fmt.Errorf("step %d: it needs exactly one action and has %d %v", i+1, len(used), used)
		}
		if step.Tool != nil && step.Tool.Name == "" {
			return fmt.Errorf("step %d: a tool needs a name", i+1)
		}
		if step.Helper != nil {
			if err := checkSteps(step.Helper.Steps); err != nil {
				return fmt.Errorf("step %d: %w", i+1, err)
			}
		}
	}
	return nil
}
