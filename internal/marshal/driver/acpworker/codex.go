package acpworker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

// maxContinues bounds how often a worker whose turn ended at a refused request
// is told to go on without it.
const maxContinues = 10

// Codex is the task of a Codex worker. Its settings are in the environment of
// the adapter.
type Codex struct {
	Brief   string   `json:"brief"`
	Mode    string   `json:"mode"`
	Model   string   `json:"model,omitempty"`
	Level   string   `json:"level,omitempty"`
	Folders []string `json:"folders,omitempty"`
}

// runCodex writes the work down as "codex exec --json" does.
func runCodex(a Adapter, _ []string, stdout, stderr io.Writer) (code int, direct error) {
	record := &codexRecord{tools: map[string]*codexCall{}}
	record.out = stdout
	tap := &tap{read: record.line}
	d, err := acp.NewCodex(acp.CodexOptions{Version: a.Marshal, Mode: a.Codex.Mode, Folders: a.Codex.Folders}, chattransport.DriverOptions{Runner: tap})
	if err != nil {
		return 0, notCarried(err.Error())
	}
	// A model or level that Codex does not take here is not left out: the
	// command line then decides about it.
	var choices []chattransport.Choice
	if a.Codex.Model != "" {
		choices = append(choices, chattransport.Choice{Option: chattransport.OptionModel, Value: a.Codex.Model})
	}
	if a.Codex.Level != "" {
		choices = append(choices, chattransport.Choice{Option: chattransport.OptionLevel, Value: a.Codex.Level})
	}
	if err := a.start(d, choices...); err != nil {
		return 0, err
	}
	connected(stdout, Connection{Adapter: a.Version})
	record.open()
	record.event("turn.started", nil)
	err = record.work(d, a.Codex.Brief)
	closed := d.Close()
	tap.end()
	record.text()
	if err != nil {
		record.event("turn.failed", map[string]any{"error": map[string]string{"message": err.Error()}})
		return a.failed(stderr, errors.Join(err, closed)), nil
	}
	record.event("turn.completed", map[string]any{"usage": record.used})
	return 0, nil
}

// codexUsage counts as Codex does: the input holds what came from the cache.
type codexUsage struct {
	Input  int64 `json:"input_tokens"`
	Cached int64 `json:"cached_input_tokens"`
	Output int64 `json:"output_tokens"`
}

// work sends the task and follows it to its end. Nobody sits at a worker, so
// what goes past its sandbox is refused.
func (r *codexRecord) work(d chattransport.SessionDriver, brief string) error {
	ctx := context.Background()
	text := brief
	for n := 0; ; n++ {
		if err := d.Send(ctx, chattransport.Turn{ID: "task-" + strconv.Itoa(n), Text: text}, chattransport.Delivery{}); err != nil {
			return err
		}
		refused, err := r.follow(ctx, d)
		if !errors.Is(err, errTurnStopped) {
			return err
		}
		if len(refused) == 0 || n == maxContinues {
			return errors.New("Codex stopped the task before it was finished")
		}
		text = "Nobody can answer permission requests in this run, so Marshal refused: " + strings.Join(refused, "; ") +
			". Do not ask for this again. Continue the task without it, and say in your final reply what you could not do."
	}
}

var errTurnStopped = errors.New("the turn was stopped")

func (r *codexRecord) follow(ctx context.Context, d chattransport.SessionDriver) (refused []string, err error) {
	for o := range d.Events() {
		if o.Ask != nil {
			about := chattransport.OneLine(o.Ask.Summary, 200)
			refused = append(refused, about)
			r.item("completed", r.next(), map[string]any{"type": "error", "message": "Marshal refused, since nobody can approve it here: " + about})
			// Not waited for: the adapter may be busy writing before it reads.
			go func() { _ = d.Decide(ctx, *o.Ask, chattransport.Decision{}) }()
			continue
		}
		if o.Event == nil {
			continue
		}
		switch e := o.Event; e.Kind {
		case chattransport.EventError:
			if e.Note == chattransport.NoteRetry {
				r.event("error", map[string]any{"message": "Reconnecting: " + e.Text})
			} else {
				r.item("completed", r.next(), map[string]any{"type": "error", "message": e.Text})
			}
		case chattransport.EventExit:
			return refused, errors.Join(errAdapterEnded, errors.New(e.Text))
		case chattransport.EventResult:
			if u := o.Usage; u != nil {
				for _, n := range []*int64{u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens} {
					if n != nil {
						r.used.Input += *n
					}
				}
				if u.CacheReadTokens != nil {
					r.used.Cached += *u.CacheReadTokens
				}
				if u.OutputTokens != nil {
					r.used.Output += *u.OutputTokens
				}
			}
			switch {
			case !e.IsError:
				return refused, nil
			case e.Text == "interrupted":
				return refused, errTurnStopped
			}
			return refused, errors.New(e.Text)
		}
	}
	return refused, errAdapterEnded
}

// codexRecord turns the adapter's updates into the events of the command line.
type codexRecord struct {
	printer
	used codexUsage // only work and what follows it use it

	said    sync.Mutex
	session string
	items   int
	message string // the ID of the open text
	words   strings.Builder
	tools   map[string]*codexCall
}

type codexCall struct {
	id      string
	item    map[string]any
	title   string
	kind    string
	command string
	server  bool
	names   struct{ Server, Tool string }
	files   []string
	kinds   map[string]string // what happened to a file
	printed strings.Builder
	exit    *int
	done    bool
}

func (r *codexRecord) event(kind string, more map[string]any) {
	event := map[string]any{"type": kind}
	for name, value := range more {
		event[name] = value
	}
	line, err := json.Marshal(event)
	if err == nil {
		r.write(line)
	}
}

func (r *codexRecord) item(phase, id string, item map[string]any) {
	item["id"] = id
	r.event("item."+phase, map[string]any{"item": item})
}

func (r *codexRecord) next() string {
	r.said.Lock()
	defer r.said.Unlock()
	return r.nextLocked()
}

func (r *codexRecord) nextLocked() string {
	r.items++
	return "item_" + strconv.Itoa(r.items-1)
}

// text ends the open message.
func (r *codexRecord) text() {
	r.said.Lock()
	defer r.said.Unlock()
	r.textLocked()
}

func (r *codexRecord) textLocked() {
	text := strings.TrimSpace(r.words.String())
	r.words.Reset()
	r.message = ""
	if text != "" {
		r.item("completed", r.nextLocked(), map[string]any{"type": "agent_message", "text": text})
	}
}

type codexUpdate struct {
	Kind    string `json:"sessionUpdate"`
	Message string `json:"messageId"`

	ID     string          `json:"toolCallId"`
	Title  string          `json:"title"`
	Tool   string          `json:"kind"`
	Status string          `json:"status"`
	Input  json.RawMessage `json:"rawInput"`
	Output json.RawMessage `json:"rawOutput"`
	Places []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Content json.RawMessage `json:"content"`
	Meta    struct {
		Server bool        `json:"is_mcp_tool_call"`
		Whole  *codexPiece `json:"terminal_output"`
		Piece  *codexPiece `json:"terminal_output_delta"`
		Exit   *struct {
			Code *int `json:"exit_code"`
		} `json:"terminal_exit"`
	} `json:"_meta"`

	Entries []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"entries"`
}

type codexPiece struct {
	Data string `json:"data"`
}

// line reads a line of the adapter and leaves it to the protocol too.
func (r *codexRecord) line(line []byte) (taken bool) {
	var in struct {
		Method string `json:"method"`
		Result struct {
			Session string `json:"sessionId"`
		} `json:"result"`
		Params struct {
			Session string      `json:"sessionId"`
			Update  codexUpdate `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &in) != nil {
		return false
	}
	r.said.Lock()
	defer r.said.Unlock()
	switch {
	case in.Result.Session != "" && r.session == "":
		r.session = in.Result.Session
		r.event("thread.started", map[string]any{"thread_id": r.session})
	case in.Method == "session/update" && in.Params.Session == r.session: // not that of a sub-agent
		r.update(in.Params.Update)
	}
	return false
}

func (r *codexRecord) update(u codexUpdate) {
	switch u.Kind {
	case "agent_message_chunk":
		var content struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(u.Content, &content)
		if u.Message != r.message {
			r.textLocked()
		}
		r.message = u.Message
		r.words.WriteString(content.Text)
	case "agent_thought_chunk":
		r.textLocked()
	case "plan":
		list := []map[string]any{}
		for _, e := range u.Entries {
			list = append(list, map[string]any{"text": e.Content, "completed": e.Status == "completed"})
		}
		r.item("updated", "plan", map[string]any{"type": "todo_list", "items": list})
	case "tool_call", "tool_call_update":
		if u.ID != "" {
			r.tool(u)
		}
	}
}

func (r *codexRecord) tool(u codexUpdate) {
	c := r.tools[u.ID]
	fresh := c == nil
	if fresh {
		c = &codexCall{}
		r.tools[u.ID] = c
	}
	if c.done {
		return
	}
	c.read(u)
	if fresh {
		r.textLocked()
		c.id = r.nextLocked()
		if item := c.describe("in_progress"); item != nil {
			r.item("started", c.id, item)
		}
	}
	if u.Status != "completed" && u.Status != "failed" {
		return
	}
	c.done = true
	if item := c.describe(u.Status); item != nil {
		r.item("completed", c.id, item)
	}
	c.printed.Reset()
}

// read takes what an update adds to a call.
func (c *codexCall) read(u codexUpdate) {
	if u.Title != "" {
		c.title = u.Title
	}
	if u.Tool != "" {
		c.kind = u.Tool
	}
	c.server = c.server || u.Meta.Server
	var in struct {
		Command json.RawMessage `json:"command"`
		Server  string          `json:"server"`
		Tool    string          `json:"tool"`
	}
	if json.Unmarshal(u.Input, &in) == nil {
		var words []string
		switch {
		case json.Unmarshal(in.Command, &words) == nil && len(words) > 0:
			c.command = strings.Join(words, " ")
		default:
			_ = json.Unmarshal(in.Command, &c.command)
		}
		if in.Tool != "" {
			c.names.Server, c.names.Tool = in.Server, in.Tool
		}
	}
	for _, p := range u.Places {
		if p.Path != "" && !slices.Contains(c.files, p.Path) {
			c.files = append(c.files, p.Path)
		}
	}
	var diffs []struct {
		Path string `json:"path"`
		Meta struct {
			Kind string `json:"kind"`
		} `json:"_meta"`
	}
	if json.Unmarshal(u.Content, &diffs) == nil {
		for _, d := range diffs {
			if d.Path != "" && d.Meta.Kind != "" {
				if c.kinds == nil {
					c.kinds = map[string]string{}
				}
				c.kinds[d.Path] = d.Meta.Kind
			}
		}
	}
	for _, piece := range []*codexPiece{u.Meta.Whole, u.Meta.Piece} {
		if piece != nil && c.printed.Len() < maxPrinted {
			c.printed.WriteString(piece.Data)
		}
	}
	if u.Meta.Exit != nil && u.Meta.Exit.Code != nil {
		c.exit = u.Meta.Exit.Code
	}
	var out struct {
		Code *int   `json:"exit_code"`
		Text string `json:"formatted_output"`
	}
	if json.Unmarshal(u.Output, &out) == nil {
		if out.Code != nil {
			c.exit = out.Code
		}
		if c.printed.Len() == 0 {
			c.printed.WriteString(out.Text)
		}
	}
	if u.Status == "completed" || u.Status == "failed" {
		var content []struct {
			Content struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if c.printed.Len() == 0 && json.Unmarshal(u.Content, &content) == nil {
			for _, part := range content {
				c.printed.WriteString(part.Content.Text)
			}
		}
	}
}

// maxPrinted bounds what is kept of the output of one command.
const maxPrinted = 1 << 20

// describe is the call as the command line writes it.
func (c *codexCall) describe(status string) map[string]any {
	switch {
	case c.server:
		if c.names.Tool == "" {
			c.names.Server, c.names.Tool, _ = strings.Cut(c.title, ": ")
		}
		return map[string]any{"type": "mcp_tool_call", "server": c.names.Server, "tool": c.names.Tool, "status": status}
	case c.command != "" || c.kind == "execute":
		command := c.command
		if command == "" {
			command = c.title
		}
		return map[string]any{"type": "command_execution", "command": command, "aggregated_output": c.printed.String(), "exit_code": c.exit, "status": status}
	case c.kind == "edit" || c.kind == "delete" || c.kind == "move":
		changes := []map[string]any{}
		for _, file := range c.files {
			changes = append(changes, map[string]any{"path": file, "kind": cmp.Or(c.kinds[file], "update")})
		}
		return map[string]any{"type": "file_change", "changes": changes, "status": status}
	case c.kind == "fetch" || c.kind == "search":
		return map[string]any{"type": "web_search", "query": c.title}
	}
	return map[string]any{"type": "other_tool", "description": c.title, "status": status}
}
