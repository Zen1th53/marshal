package acpworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

// runClaude prints Claude Code's own record of the work, which the adapter
// passes on as it is, in the form of --output-format stream-json.
func runClaude(a Adapter, cli []string, stdout, stderr io.Writer) (code int, direct error) {
	task, err := readClaudeLine(cli[1:])
	if err != nil {
		return 0, err
	}
	task.options.Version = a.Marshal
	record := &claudeRecord{news: make(chan struct{}, 1)}
	record.out, record.quiet = stdout, task.quiet
	tap := &tap{Runner: chattransport.ExecRunner{}, read: record.line}
	d, err := acp.NewClaude(task.options, chattransport.DriverOptions{Runner: tap})
	if err != nil {
		return 0, notCarried(err.Error())
	}
	if err := a.start(d); err != nil {
		return 0, err
	}
	connected(stdout, Connection{Adapter: a.Version})
	record.open()
	if task.brief, err = givenBrief(task.brief); err == nil {
		err = claudeWork(d, "task", task.brief, record)
	}
	closed := d.Close()
	tap.end()
	record.end()
	if err == nil || record.over() {
		if record.failed {
			return 1, nil // as the command line ends when its result is an error
		}
		return 0, nil
	}
	return a.failed(stderr, errors.Join(err, closed)), nil
}

// claudeWork sends the task and follows it to its end. Nobody sits at a worker:
// what the launch does not allow is refused, as the command line does.
//
// The answer to the task is not the end while a helper or a command works in the
// background: Claude Code then goes on by itself when that is done, and ends with
// another result. It is idle after a helper, but also beside a command. As on the
// command line, what never ends is stopped after backgroundWait.
func claudeWork(d chattransport.SessionDriver, turn, brief string, record *claudeRecord) error {
	ctx := context.Background()
	if err := d.Send(ctx, chattransport.Turn{ID: turn, Text: brief}, chattransport.Delivery{}); err != nil {
		return err
	}
	answered := false
	var waiting time.Time // for the background, since the last result
	limit := backgroundWait()
	silence := time.NewTimer(idleWait)
	defer silence.Stop()
	for {
		if finished, idle := record.now(); answered && idle {
			if !finished {
				return errors.New("Claude Code went idle without a result")
			}
			return nil
		}
		if !answered || !record.waits() {
			waiting = time.Time{}
		} else if waiting.IsZero() {
			waiting = time.Now()
		} else if limit > 0 && time.Since(waiting) >= limit {
			return nil
		}
		var o chattransport.Observation
		var more bool
		select {
		case o, more = <-d.Events():
			if !more {
				return errAdapterEnded
			}
		case <-record.news:
			silence.Reset(idleWait)
			continue
		case <-silence.C:
			if answered && record.over() {
				return nil // it did not say that it is idle, and nothing is left to wait for
			}
			silence.Reset(idleWait)
			continue
		}
		switch {
		case o.Ask != nil:
			// Not waited for: the adapter may be busy writing before it reads.
			go func() { _ = d.Decide(ctx, *o.Ask, chattransport.Decision{}) }()
		case o.Event == nil:
		case o.Event.Kind == chattransport.EventResult && o.Event.IsError:
			return errors.New(o.Event.Text)
		case o.Event.Kind == chattransport.EventResult:
			answered = true
		case o.Event.Kind == chattransport.EventExit:
			return errors.Join(errAdapterEnded, errors.New(o.Event.Text))
		}
	}
}

// backgroundWait is how long Claude Code's command line waits for its background
// after a result, by the same setting. 0 is without an end.
func backgroundWait() time.Duration {
	if ms, err := strconv.Atoi(os.Getenv("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS")); err == nil && ms >= 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return 10 * time.Minute
}

// idleWait bounds the silence after a result when Claude Code does not say that
// it is idle.
const idleWait = 30 * time.Second

type task struct {
	brief   string // empty: it comes on the standard input
	options acp.ClaudeOptions
	quiet   bool // only the result is printed, as with --output-format json
}

// claudeOwnChoice is Claude Code's name for the model that it takes when the
// command line names none.
const claudeOwnChoice = "default"

// readClaudeLine reads the command line of a worker. Whatever it does not know
// keeps the worker on that command line, so that nothing is lost silently.
func readClaudeLine(args []string) (t task, err error) {
	t.options.Unattended = true
	// The command line leaves these out when nobody is there to answer.
	t.options.Without = []string{"EnterPlanMode", "ExitPlanMode"}
	briefs, turns := 0, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			t.brief = arg
			briefs++
			continue
		}
		switch arg {
		case "-p", "--verbose":
			continue
		case "--strict-mcp-config":
			t.options.OnlyMCPServers = true
			continue
		}
		if i++; i == len(args) {
			return t, notCarried("the option " + arg)
		}
		value := args[i]
		switch {
		case arg == "--output-format" && (value == "stream-json" || value == "json"):
			t.quiet = value == "json"
		case arg == "--permission-prompts" && value == "none": // nobody is there anyway
		case arg == "--max-turns":
			turns = true
		case arg == "--allowed-tools" && value == "":
			t.options.Tools = []string{}
		case arg == "--permission-mode" && (value == "acceptEdits" || value == "plan"):
			t.options.Mode = value
		case arg == "--model":
			t.options.Model = value
		case arg == "--effort":
			t.options.Level = value
		case arg == "--settings" && json.Valid([]byte(value)) && strings.HasPrefix(value, "{"):
			t.options.Settings = json.RawMessage(value)
		case arg == "--mcp-config":
			if t.options.Servers, err = readServers(value); err != nil {
				return t, notCarried("the list of tool servers")
			}
		default:
			return t, notCarried("the option " + chattransport.OneLine(arg, 80))
		}
	}
	switch {
	case briefs > 1 || briefs == 1 && strings.TrimSpace(t.brief) == "":
		return t, notCarried("a launch without one task")
	case turns && t.options.Tools == nil: // without a tool there is one turn
		return t, notCarried("a number of turns")
	case t.options.Model == "":
		t.options.Model = claudeOwnChoice
	}
	return t, nil
}

func readServers(path string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	return file.Servers, nil
}

// claudeRecord takes Claude Code's own messages out of the adapter's stream.
type claudeRecord struct {
	printer
	quiet bool          // print the last result only
	news  chan struct{} // a message arrived; holds one

	state            sync.Mutex
	finished, failed bool // of the last result; not finished once work follows it
	rests            bool // idle by its own word
	tasks            int  // in the background
	late             []json.RawMessage
	answer           json.RawMessage // the last result
}

// now reports whether the work has its result, and whether Claude Code is idle
// with nothing in the background.
func (r *claudeRecord) now() (finished, idle bool) {
	r.state.Lock()
	defer r.state.Unlock()
	return r.finished, r.rests && r.tasks == 0
}

// waits reports whether there is a result and only the background still works.
func (r *claudeRecord) waits() bool {
	r.state.Lock()
	defer r.state.Unlock()
	return r.finished && r.tasks > 0
}

// over reports whether a result is there and no work is known that follows it.
func (r *claudeRecord) over() bool {
	r.state.Lock()
	defer r.state.Unlock()
	return r.finished && r.tasks == 0
}

// end prints what a quiet record has kept.
func (r *claudeRecord) end() {
	r.state.Lock()
	defer r.state.Unlock()
	if r.quiet && r.answer != nil {
		r.write(r.answer)
	}
}

func (r *claudeRecord) line(line []byte) (taken bool) {
	message, own := claudeMessage(line)
	if own {
		r.print(message)
		select {
		case r.news <- struct{}{}:
		default:
		}
	}
	return own
}

// claudeMessage takes Claude Code's own message out of a notification.
func claudeMessage(line []byte) (message json.RawMessage, ok bool) {
	if !bytes.Contains(line, []byte(acp.ClaudeRawMessage)) {
		return nil, false
	}
	var in struct {
		Method string `json:"method"`
		Params struct {
			Message json.RawMessage `json:"message"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &in) != nil || in.Method != acp.ClaudeRawMessage {
		return nil, false
	}
	return in.Params.Message, true
}

func (r *claudeRecord) print(message json.RawMessage) {
	var about struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Replay  bool   `json:"isReplay"`
		Error   bool   `json:"is_error"`
		State   string `json:"state"`
		Tasks   []any  `json:"tasks"`
	}
	if json.Unmarshal(message, &about) != nil || !slices.Contains(acp.ClaudeRecord, about.Type) {
		return
	}
	r.state.Lock()
	defer r.state.Unlock()
	// The adapter asks Claude Code for these two; the command line has neither.
	if about.Replay {
		return
	}
	if about.Subtype == "session_state_changed" {
		if r.rests = about.State == "idle"; !r.rests {
			r.finished = false
		}
		return
	}
	if about.Subtype == "background_tasks_changed" {
		if r.tasks > 0 && len(about.Tasks) == 0 {
			r.rests = false // Claude Code goes on with what it got
		}
		r.tasks = len(about.Tasks)
	}
	switch {
	case about.Type == "result":
		r.finished, r.failed, r.rests, r.answer = true, about.Error, false, message
	case r.finished && (about.Type == "system" || about.Type == "rate_limit_event"):
		// The result is the last line of a record, and readers look there. This
		// is written only when more work follows.
		r.late = append(r.late, message)
		return
	case about.Type != "system" && about.Type != "rate_limit_event":
		r.finished = false
	}
	if r.quiet {
		return
	}
	for _, m := range r.late {
		r.write(m)
	}
	r.late = nil
	r.write(message)
}
