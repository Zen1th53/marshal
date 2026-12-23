package acpworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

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
	record := &claudeRecord{}
	record.out = stdout
	tap := &tap{read: record.line}
	d, err := acp.NewClaude(task.options, chattransport.DriverOptions{Runner: tap})
	if err != nil {
		return 0, notCarried(err.Error())
	}
	if err := a.start(d); err != nil {
		return 0, err
	}
	connected(stdout, Connection{Adapter: a.Version})
	record.open()
	err = claudeWork(d, task.brief)
	closed := d.Close()
	tap.end()
	switch {
	case record.finished && record.failed:
		return 1, nil // as the command line ends when its result is an error
	case record.finished:
		return 0, nil
	case err == nil:
		err = errors.New("it ended the task without a result")
	}
	return a.failed(stderr, errors.Join(err, closed)), nil
}

// claudeWork sends the task and follows it to its end. Nobody sits at a worker:
// what the launch does not allow is refused, as the command line does.
func claudeWork(d chattransport.SessionDriver, brief string) error {
	ctx := context.Background()
	if err := d.Send(ctx, chattransport.Turn{ID: "task", Text: brief}, chattransport.Delivery{}); err != nil {
		return err
	}
	for o := range d.Events() {
		switch {
		case o.Ask != nil:
			// Not waited for: the adapter may be busy writing before it reads.
			go func() { _ = d.Decide(ctx, *o.Ask, chattransport.Decision{}) }()
		case o.Event == nil:
		case o.Event.Kind == chattransport.EventResult && o.Event.IsError:
			return errors.New(o.Event.Text)
		case o.Event.Kind == chattransport.EventResult:
			return nil
		case o.Event.Kind == chattransport.EventExit:
			return errors.Join(errAdapterEnded, errors.New(o.Event.Text))
		}
	}
	return errAdapterEnded
}

type task struct {
	brief   string
	options acp.ClaudeOptions
}

// readClaudeLine reads the command line of a worker. Whatever it does not know
// keeps the worker on that command line, so that nothing is lost silently.
func readClaudeLine(args []string) (t task, err error) {
	t.options.Unattended = true
	// The command line leaves these out when nobody is there to answer.
	t.options.Without = []string{"EnterPlanMode", "ExitPlanMode", "PushNotification"}
	briefs := 0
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
		case arg == "--output-format" && value == "stream-json":
		case arg == "--permission-mode" && value == "acceptEdits":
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
	if briefs != 1 || strings.TrimSpace(t.brief) == "" {
		return t, notCarried("a launch without one task")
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
	finished, failed bool // of the last result
}

func (r *claudeRecord) line(line []byte) (taken bool) {
	message, own := claudeMessage(line)
	if own {
		r.print(message)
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
	}
	if json.Unmarshal(message, &about) != nil || !slices.Contains(acp.ClaudeRecord, about.Type) {
		return
	}
	// The adapter asks Claude Code for these two; the command line has neither.
	if about.Replay || about.Subtype == "session_state_changed" {
		return
	}
	switch {
	case about.Type == "result":
		r.finished, r.failed = true, about.Error
	case r.finished && (about.Type == "system" || about.Type == "rate_limit_event"):
		return // the result is the last line of a record, and readers look there
	}
	r.write(message)
}
