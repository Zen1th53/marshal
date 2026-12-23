package chattransport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// Claude Code offers its own functions as control requests on the pipe that
// also carries the messages. Only a ClaudeSession uses them. A request that a
// version does not know, or does not answer, takes away that one function; the
// conversation goes on without it.
//
// Everything here is read leniently: a field of an unexpected type is a field
// the provider did not send.

const (
	// claudeControlWait bounds the wait for the answer to a control request.
	claudeControlWait = 15 * time.Second
	// claudeChoiceWait is the shorter one of a choice, for which the owner
	// waits. An answer that comes later still counts.
	claudeChoiceWait = 5 * time.Second

	claudeQuestionTool = "AskUserQuestion"

	claudeInitialize = "initialize"
	claudeInterrupt  = "interrupt"
	claudeSetModel   = "set_model"
	claudeSetFlags   = "apply_flag_settings"
	claudeSetMode    = "set_permission_mode"
	claudeGetContext = "get_context_usage"
)

var (
	// claudeContextFrom is the first version with a short context report.
	claudeContextFrom = version{2, 1, 257}
	// claudeThinkingFrom is the oldest version that is known to take the
	// launch arguments below. An older one could refuse to start.
	claudeThinkingFrom = version{2, 1, 309}
)

// claudeThinkingArgs asks for a readable summary of the thinking, which Claude
// leaves out otherwise. A launch that already decides about thinking is left
// alone, and so is an owner whose own Claude Code settings do.
func claudeThinkingArgs(v version, s Session) []string {
	if v.less(claudeThinkingFrom) {
		return nil
	}
	for _, a := range s.Args {
		if strings.HasPrefix(a, "--thinking") || strings.HasPrefix(a, "--max-thinking-tokens") {
			return nil
		}
	}
	if slices.ContainsFunc(claudeThinkingVariables, func(name string) bool { return claudeEnvironment(s, name) }) || claudeSettingsLimitThinking(s) {
		return nil
	}
	return []string{"--thinking=adaptive", "--thinking-display=summarized"}
}

func claudeEnvironment(s Session, name string) bool {
	return slices.ContainsFunc(s.Env, func(e string) bool {
		value, ok := strings.CutPrefix(e, name+"=")
		return ok && value != ""
	})
}

// claudeNative is what a line of output says beside its events.
type claudeNative struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	UUID    string `json:"uuid"`
	Parent  string `json:"parent_tool_use_id"`

	// system/init, sent at the start of every turn
	Version  string         `json:"claude_code_version"`
	Model    string         `json:"model"`
	Mode     string         `json:"permissionMode"` // also in system/status
	Slash    []string       `json:"slash_commands"`
	Terminal []string       `json:"terminal_slash_commands"`
	Skills   []string       `json:"skills"`
	Servers  []claudeServer `json:"mcp_servers"`

	Tools []string `json:"tools"`

	Commands []claudeCommand `json:"commands"` // system/commands_changed

	// system/task_started and system/task_notification
	Task        string `json:"task_id"`
	TaskCall    string `json:"tool_use_id"`
	Description string `json:"description"`
	Report      string `json:"summary"` // what a helper that ended has to say
	Status      string `json:"status"`
	TaskType    string `json:"task_type"`

	// command_lifecycle
	Command string `json:"command_uuid"`
	State   string `json:"state"`

	Message    json.RawMessage `json:"message"`
	ToolResult json.RawMessage `json:"tool_use_result"`
	Result     string          `json:"result"`
	Ended      string          `json:"terminal_reason"`

	Limits struct {
		Windows  map[string]claudeWindow `json:"unifiedWindows"`
		Status   string                  `json:"status"`
		Kind     string                  `json:"rateLimitType"` // the limit that Status is about
		ResetsAt int64                   `json:"resetsAt"`
	} `json:"rate_limit_info"`

	RequestID string `json:"request_id"` // control_request, control_cancel_request
	Request   struct {
		Subtype  string          `json:"subtype"`
		ToolName string          `json:"tool_name"`
		Input    json.RawMessage `json:"input"`
		Call     string          `json:"tool_use_id"`
	} `json:"request"`
	Response struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Error     string          `json:"error"`
		Response  json.RawMessage `json:"response"`
	} `json:"response"`
}

type claudeServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// claudeCommand is an entry of the list with descriptions. The line at the start
// of a turn can call the same command by one of its aliases.
type claudeCommand struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Aliases     []string `json:"aliases"`
}

// claudeScreenCommands need Claude's own screen, so they do not work in a
// message. Claude marks them only when the first turn starts, and its own list
// then replaces this one.
var claudeScreenCommands = []string{"doctor", "send-to-project", "color", "focus", "reload-plugins"}

type claudeModel struct {
	Value    string   `json:"value"`
	Resolved string   `json:"resolvedModel"`
	Name     string   `json:"displayName"`
	Levels   []string `json:"supportedEffortLevels"`
	Auto     *bool    `json:"supportsAutoMode"`
}

type claudeWindow struct {
	Used     *float64 `json:"utilization"`
	ResetsAt int64    `json:"resetsAt"`
}

func readClaudeNative(line []byte) *claudeNative {
	n := &claudeNative{}
	// A field of another type is skipped and the rest is still read.
	if err := json.Unmarshal(line, n); err != nil {
		if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
			return &claudeNative{}
		}
	}
	return n
}

// claudeOutput is one line of output for a ClaudeSession.
type claudeOutput struct {
	events []Event
	native *claudeNative
	next   string // after a result: the message Claude goes on with by itself
}

// pass hands a line on, unless it says nothing.
func (c *Claude) pass(ctx context.Context, o claudeOutput) {
	if o.native != nil && len(o.events) == 0 {
		switch o.native.Type {
		case "control_request", "control_cancel_request", "control_response", "rate_limit_event":
		case "system":
			switch o.native.Subtype {
			case "init", "status", "commands_changed", "task_started", "task_notification":
			default:
				return
			}
		default:
			return
		}
	}
	select {
	case c.native <- o:
	case <-ctx.Done():
	}
}

// follow gives the events of a line their turn. It keeps track of messages that
// were added to a running turn: Claude says when it takes one up, and one that
// came too late starts a turn of its own.
func (c *Claude) follow(n *claudeNative, events []Event, gen int) claudeOutput {
	c.mu.Lock()
	defer c.mu.Unlock()
	o := claudeOutput{native: n}
	if n.Type == "command_lifecycle" && n.Command != "" {
		added := slices.Index(c.added, n.Command)
		current := n.Command == c.turnID
		c.tracked = c.tracked || added >= 0 || current
		switch {
		case added >= 0 && (n.State == "started" || n.State == "cancelled"):
			c.added = slices.Delete(c.added, added, added+1)
			if n.State == "cancelled" {
				events = append(events, Event{Kind: EventError, TurnID: n.Command, IsError: true, Text: "Claude Code did not take the added message"})
			}
		case current && n.State == "started":
			c.begun, c.begins = true, true
		case current && n.State == "cancelled" && !c.begun:
			// Claude dropped the message before it began, so no result comes.
			events = append(events, Event{Kind: EventResult, IsError: true, Text: "interrupted"})
		}
	}
	// Claude also begins turns by itself, when work in the background ends. What
	// it says before it takes up the message belongs to such a turn.
	itself := c.begins && !c.begun && c.turnID != "" && n.Type != "command_lifecycle"
	for _, e := range events {
		if e.TurnID == "" && !itself {
			e.TurnID = c.turnID
		}
		switch e.Kind {
		case EventSession:
			if e.SessionID != "" && c.gen == gen {
				c.sessionID = e.SessionID
			}
		case EventText:
			c.said = c.said || n.Parent == ""
		case EventResult:
			// The result repeats the text of the turn. It counts only when
			// nothing else brought it.
			if !e.IsError && !c.said && strings.TrimSpace(n.Result) != "" {
				o.events = append(o.events, Event{Kind: EventText, TurnID: e.TurnID, Text: n.Result})
			}
			if c.said = false; itself {
				break // the message still waits for its own turn
			}
			c.turnID, c.begun = "", false
			if len(c.added) > 0 {
				c.turnID, c.added = c.added[0], c.added[1:]
				o.next = c.turnID
			}
		}
		o.events = append(o.events, e)
	}
	return o
}

// takesAdditions reports whether a message can join the running turn. Claude has
// to name the messages it takes up; without that nobody could tell a message
// that joined from one that waits.
func (c *Claude) takesAdditions() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tracked
}

// control writes one line that is not a message. It never starts a process.
func (c *Claude) control(line any) error {
	data, err := json.Marshal(line)
	if err != nil {
		return err
	}
	c.mu.Lock()
	proc := c.proc
	c.mu.Unlock()
	if proc == nil {
		return ErrNotRunning
	}
	return c.write(proc, data)
}

type claudeSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// checkClaudeAttachments refuses what a message to Claude Code cannot carry.
func checkClaudeAttachments(list []Attachment) error {
	for _, a := range list {
		switch a.MediaType {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			if len(a.Data) == 0 {
				return Refuse(errors.New("a picture is empty"))
			}
		default:
			return Unsupported("claude", "an attachment of the type "+OneLine(a.MediaType, 40))
		}
	}
	return nil
}

// claudePictures puts pictures before the text, each after its name.
func claudePictures(list []Attachment) []claudeInput {
	var out []claudeInput
	for _, a := range list {
		if name := OneLine(a.Name, 120); name != "" {
			out = append(out, claudeInput{Type: "text", Text: "Attached picture: " + name})
		}
		out = append(out, claudeInput{Type: "image", Source: &claudeSource{Type: "base64", MediaType: a.MediaType, Data: base64.StdEncoding.EncodeToString(a.Data)}})
	}
	return out
}

// claudeCall is a control request under way.
type claudeCall struct {
	kind  string
	apply func(json.RawMessage) // runs in forward when Claude agreed
	done  chan struct{}
	err   error // valid after done
}

// claudeRefusal is Claude's own no to a control request. Nothing changed.
type claudeRefusal struct{ text string }

func (e claudeRefusal) Error() string { return "Claude Code refused it: " + OneLine(e.text, 200) }

// unknown reports whether this version does not know the request at all.
func (e claudeRefusal) unknown() bool {
	text := strings.ToLower(e.text)
	return strings.Contains(text, "control request") && (strings.Contains(text, "unsupported") || strings.Contains(text, "unknown"))
}

// ask sends a control request. Its answer comes with the output, so forward must
// never wait for it. apply, if set, runs in forward before done is closed.
func (d *ClaudeSession) ask(g *claudeGeneration, kind string, fields map[string]any, apply func(json.RawMessage)) *claudeCall {
	call := &claudeCall{kind: kind, apply: apply, done: make(chan struct{})}
	d.mu.Lock()
	g.callSeq++
	id := fmt.Sprintf("marshal-%d-%d", g.number, g.callSeq)
	g.calls[id] = call
	d.mu.Unlock()
	request := map[string]any{"subtype": kind}
	for k, v := range fields {
		request[k] = v
	}
	go func() {
		if kind != claudeInitialize {
			<-g.greeted
		}
		err := g.claude.control(map[string]any{"type": "control_request", "request_id": id, "request": request})
		if kind == claudeInitialize {
			close(g.greeted)
		}
		if err != nil {
			d.answered(g, id, nil, err)
		}
	}()
	return call
}

// answered ends a call once.
func (d *ClaudeSession) answered(g *claudeGeneration, id string, reply json.RawMessage, err error) {
	d.mu.Lock()
	call := g.calls[id]
	delete(g.calls, id)
	if no, ok := errors.AsType[claudeRefusal](err); call != nil && ok && no.unknown() {
		g.facts.off[call.kind] = true
	} else if call != nil && err == nil {
		delete(g.facts.off, call.kind) // it was only slow
	}
	d.mu.Unlock()
	if call == nil {
		return
	}
	if call.err = err; err == nil && call.apply != nil {
		call.apply(reply)
	}
	close(call.done)
}

// wait returns when the call is answered. A request without an answer is not
// offered again, unless the answer still comes.
func (d *ClaudeSession) wait(ctx context.Context, g *claudeGeneration, call *claudeCall) error {
	limit := claudeControlWait
	switch call.kind {
	case claudeSetModel, claudeSetFlags, claudeSetMode:
		limit = claudeChoiceWait
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-call.done:
		return call.err
	case <-g.ctx.Done():
		return fmt.Errorf("%w: the process ended before it answered", ErrNotRunning)
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		d.mu.Lock()
		g.facts.off[call.kind] = true
		d.mu.Unlock()
		g.nudge()
		return errors.New("Claude Code did not answer")
	}
}

// nudge makes forward look at the facts again.
func (g *claudeGeneration) nudge() {
	select {
	case g.poke <- struct{}{}:
	default:
	}
}

// greet asks for the lists of models and commands and for the account. Until
// that is settled no facts are reported, so the first report is a full one.
func (d *ClaudeSession) greet(g *claudeGeneration) {
	call := d.ask(g, claudeInitialize, nil, func(reply json.RawMessage) {
		var a claudeGreeting
		_ = json.Unmarshal(reply, &a) // lenient, see above
		d.mu.Lock()
		g.facts.greeting(a)
		g.facts.settled = true
		d.mu.Unlock()
	})
	go func() {
		if d.wait(g.ctx, g, call) != nil {
			d.mu.Lock()
			g.facts.settled = true
			d.mu.Unlock()
			g.nudge()
		}
		d.askContext(g)
	}()
}

// askContext reads how full the conversation is. Some versions keep messages
// waiting during this reading, so it only happens between turns.
func (d *ClaudeSession) askContext(g *claudeGeneration) {
	d.mu.Lock()
	v, ok := parseVersion(g.facts.version)
	idle := !g.ended && g.running == "" && !g.reading && !g.facts.off[claudeGetContext] && ok && !v.less(claudeContextFrom)
	g.reading = g.reading || idle
	d.mu.Unlock()
	if !idle {
		return
	}
	call := d.ask(g, claudeGetContext, map[string]any{"detail": "summary"}, func(reply json.RawMessage) {
		var a struct {
			Used *int64 `json:"totalTokens"`
			Size *int64 `json:"rawMaxTokens"`
		}
		_ = json.Unmarshal(reply, &a)
		now := ContextFacts{At: time.Now()}
		if a.Used != nil && *a.Used >= 0 {
			now.Used = a.Used
		}
		if a.Size != nil && *a.Size > 0 {
			now.Size = a.Size
		}
		if now.Used == nil && now.Size == nil {
			return
		}
		d.mu.Lock()
		g.facts.context = now
		d.mu.Unlock()
	})
	go func() {
		_ = d.wait(g.ctx, g, call)
		d.mu.Lock()
		g.reading = false
		d.mu.Unlock()
	}()
}

// Configure sets the model, level or mode of the running process.
func (d *ClaudeSession) Configure(ctx context.Context, c Choice) error {
	if err := ctx.Err(); err != nil {
		return Refuse(err)
	}
	d.mu.Lock()
	g, err := d.usable()
	if err == nil {
		err = g.facts.report().Offers(c)
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	var call *claudeCall
	agreed := func(set func(*claudeFacts, json.RawMessage)) func(json.RawMessage) {
		return func(reply json.RawMessage) {
			d.mu.Lock()
			set(&g.facts, reply)
			d.mu.Unlock()
			d.report(g, true)
		}
	}
	switch c.Option {
	case OptionModel:
		call = d.ask(g, claudeSetModel, map[string]any{"model": c.Value}, agreed(func(f *claudeFacts, reply json.RawMessage) {
			var a struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(reply, &a)
			f.choose(c.Value, a.Model)
		}))
	case OptionLevel:
		call = d.ask(g, claudeSetFlags, map[string]any{"settings": map[string]string{"effortLevel": c.Value}},
			agreed(func(f *claudeFacts, _ json.RawMessage) { f.level = c.Value }))
	case OptionMode:
		call = d.ask(g, claudeSetMode, map[string]any{"mode": c.Value}, agreed(func(f *claudeFacts, reply json.RawMessage) {
			var a struct {
				Mode string `json:"mode"`
			}
			_ = json.Unmarshal(reply, &a)
			if f.mode = a.Mode; f.mode == "" {
				f.mode = c.Value
			}
		}))
	}
	err = d.wait(ctx, g, call)
	if no, ok := errors.AsType[claudeRefusal](err); ok {
		g.nudge()
		if no.unknown() {
			return Refuse(fmt.Errorf("choosing a %s in a running session is %w", c.Option, ErrUnsupported))
		}
		return Refuse(no)
	}
	if err != nil {
		return fmt.Errorf("it is not known whether the %s changed: %w", c.Option, err)
	}
	if c.Option == OptionModel {
		d.askContext(g) // another model can have another size
	}
	return nil
}

// Interrupt stops the running turn. The turn ends with Claude's own result.
func (d *ClaudeSession) Interrupt(ctx context.Context, turn TurnID) error {
	if err := ctx.Err(); err != nil {
		return Refuse(err)
	}
	d.mu.Lock()
	g, err := d.usable()
	switch {
	case err != nil:
	case g.facts.off[claudeInterrupt]:
		err = Unsupported("claude", "interrupting a turn")
	case turn == "" || g.running != turn:
		err = Refuse(fmt.Errorf("%w: turn %s", ErrNotRunning, turn))
	default:
		g.stopping = turn // from here on nothing of this turn can be allowed
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	waiting := false
	err = d.wait(ctx, g, d.ask(g, claudeInterrupt, nil, func(reply json.RawMessage) {
		var a struct {
			Queued []string `json:"still_queued"`
		}
		_ = json.Unmarshal(reply, &a)
		if waiting = slices.Contains(a.Queued, string(turn)); !waiting {
			d.withdraw(g, func(a claudeAsk) bool { return a.turn == turn })
		}
	}))
	no, refused := errors.AsType[claudeRefusal](err)
	if err == nil && waiting {
		no, refused = claudeRefusal{"it has not begun the message yet"}, true
	}
	if !refused {
		if err != nil {
			return fmt.Errorf("it is not known whether turn %s stops: %w", turn, err)
		}
		return nil
	}
	d.mu.Lock()
	if g.stopping == turn {
		g.stopping = ""
	}
	d.mu.Unlock()
	if no.unknown() {
		return Unsupported("claude", "interrupting a turn")
	}
	return Refuse(no)
}

// stopUnanswered reports whether an interrupt is under way. The caller holds
// ClaudeSession.mu.
func (g *claudeGeneration) stopUnanswered() bool {
	if g.facts.off[claudeInterrupt] {
		return false
	}
	for _, call := range g.calls {
		if call.kind == claudeInterrupt {
			return true
		}
	}
	return false
}

// withdraw takes back requests that wait for the owner. It runs in forward.
func (d *ClaudeSession) withdraw(g *claudeGeneration, match func(claudeAsk) bool) {
	d.mu.Lock()
	gone := map[string]claudeAsk{}
	for id, a := range g.asks {
		if match(a) {
			gone[id] = a
			delete(g.asks, id)
		}
	}
	d.mu.Unlock()
	for id, a := range gone {
		_ = g.claude.Decide(context.Background(), a.native, Decision{Message: "The request was taken back before the owner decided."})
		d.emit(Observation{Generation: g.number, Turn: a.turn, Withdrawn: id, Event: &Event{Kind: EventAskWithdrawn, TurnID: string(a.turn)}})
	}
}

// heed takes in what a line says beside its events. It runs in forward.
func (d *ClaudeSession) heed(g *claudeGeneration, n *claudeNative) {
	switch n.Type {
	case "control_response":
		r := n.Response
		if r.Subtype == "success" {
			d.answered(g, r.RequestID, r.Response, nil)
		} else {
			d.answered(g, r.RequestID, nil, claudeRefusal{r.Error})
		}
	case "control_request":
		if n.Request.Subtype == "can_use_tool" && n.Request.ToolName != "" && n.RequestID != "" {
			d.askedOnPipe(g, n)
			return
		}
		// Without an answer Claude would wait for ever, and no answer of ours may
		// allow anything.
		go func() {
			_ = g.claude.control(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "error", "request_id": n.RequestID, "error": "Marshal does not support this request",
			}})
		}()
	case "control_cancel_request":
		d.takenBack(g, n.RequestID)
		return
	case "rate_limit_event":
		d.mu.Lock()
		g.limits.merge(n.Limits.Windows, time.Now())
		g.limits.verdict(n.Limits.Kind, n.Limits.Status, n.Limits.ResetsAt, g.facts.report().Model, time.Now())
		d.mu.Unlock()
	case "stream_event", "result":
		return // these say nothing about the session, and there are many
	default:
		d.mu.Lock()
		g.facts.line(n)
		d.mu.Unlock()
	}
	d.report(g, false)
}

// claudePipeAsks are the permission requests that came on the pipe and wait for
// an answer there. Claude sends them when its launch names "stdio" as the
// permission tool. ClaudeSession.mu guards them.
type claudePipeAsks struct {
	open map[string]string // the ID of the ask by that of the request
	gone map[string]bool   // asks Claude took back before the owner saw them
}

// askedOnPipe puts a request before the owner like one of the permission tool.
// It runs in forward, which also surfaces the request, so it must not wait.
func (d *ClaudeSession) askedOnPipe(g *claudeGeneration, n *claudeNative) {
	ask := PermissionAsk{ID: n.Request.Call, ToolName: n.Request.ToolName, Input: n.Request.Input}
	if ask.ID == "" {
		ask.ID = "request:" + n.RequestID
	}
	d.mu.Lock()
	_, known := g.pipe.open[n.RequestID]
	if !known {
		if g.pipe.open == nil {
			g.pipe.open = map[string]string{}
		}
		g.pipe.open[n.RequestID] = ask.ID
	}
	d.mu.Unlock()
	if known {
		return // the first one still waits and gets the answer
	}
	go func() {
		answer, err := d.Asker(g.number).Ask(g.ctx, ask)
		if err != nil {
			answer = Decision{Message: "Marshal could not ask the owner: " + err.Error()}
		}
		d.mu.Lock()
		_, open := g.pipe.open[n.RequestID]
		delete(g.pipe.open, n.RequestID)
		delete(g.pipe.gone, ask.ID)
		d.mu.Unlock()
		if !open || g.ctx.Err() != nil {
			return // Claude took it back, or its process has ended
		}
		_ = g.claude.control(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "success", "request_id": n.RequestID, "response": ClaudePermissionResult(ask.Input, answer),
		}})
	}()
}

// takenBack ends a request that Claude no longer waits for. It runs in forward.
func (d *ClaudeSession) takenBack(g *claudeGeneration, request string) {
	d.mu.Lock()
	id, open := g.pipe.open[request]
	shown := false
	for _, a := range g.asks {
		shown = shown || a.native.ID == id
	}
	if open {
		delete(g.pipe.open, request)
		if !shown {
			if g.pipe.gone == nil {
				g.pipe.gone = map[string]bool{}
			}
			g.pipe.gone[id] = true
		}
	}
	d.mu.Unlock()
	if open && shown {
		d.withdraw(g, func(a claudeAsk) bool { return a.native.ID == id })
	}
}

// report puts the facts on the stream when they changed, or always when a choice
// was confirmed. It runs in forward.
func (d *ClaudeSession) report(g *claudeGeneration, always bool) {
	d.mu.Lock()
	settled, f := g.facts.settled, g.facts.report()
	d.mu.Unlock()
	if !settled || !always && reflect.DeepEqual(f, g.reported) {
		return
	}
	g.reported = f
	d.emit(Observation{Generation: g.number, Event: &Event{Kind: EventFacts}, Facts: &f})
}

// claudeGreeting is the answer to the first control request.
type claudeGreeting struct {
	Commands []claudeCommand `json:"commands"`
	Models   []claudeModel   `json:"models"`
	Account  struct {
		Email  string `json:"email"`
		Plan   string `json:"subscriptionType"`
		Token  string `json:"tokenSource"`
		APIKey string `json:"apiKeySource"`
	} `json:"account"`
	Version string `json:"claude_code_version"`
	Mode    string `json:"current_permission_mode"`
}

// claudeFacts is what one process said about itself. ClaudeSession.mu guards it.
type claudeFacts struct {
	settled bool            // the first question about them was answered or given up
	off     map[string]bool // control requests this version does not serve

	ownModel bool // the launch names a model
	ownLevel bool // the environment fixes the level

	version, account, plan string
	signIn                 SignInState

	commands []claudeCommand
	slash    []string // every command, as the last turn started
	relisted bool     // commands is newer than slash
	terminal []string // those that need Claude's own screen; nil until it says so
	skills   []string

	questions bool // Claude has its question tool
	tools     *int

	models []claudeModel
	model  string // as Claude names it
	first  string // the first model it named
	chosen string // the owner's pick, as the list names it
	level  string
	mode   string

	context ContextFacts
	servers []claudeServer

	calls   map[string]bool // calls of helpers that have no result yet
	helpers []claudeHelper
}

type claudeHelper struct {
	task       string // Claude's name for it, once it said so
	background bool
	Helper
}

func newClaudeFacts(s Session) claudeFacts {
	return claudeFacts{
		off: map[string]bool{}, calls: map[string]bool{}, questions: claudeLaunchAsks(s.Args),
		ownModel: slices.ContainsFunc(s.Args, func(a string) bool { return a == "--model" || strings.HasPrefix(a, "--model=") }),
		ownLevel: claudeEnvironment(s, "CLAUDE_CODE_EFFORT_LEVEL"),
	}
}

// claudeLaunchAsks reports whether a launch leaves Claude its question tool. A
// launch can limit the tools to a list.
func claudeLaunchAsks(args []string) bool {
	asks := true
	for i, a := range args {
		list, ok := strings.CutPrefix(a, "--tools=")
		if a == "--tools" && i+1 < len(args) {
			list, ok = args[i+1], true
		}
		if ok {
			tools := strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
			asks = slices.Contains(tools, claudeQuestionTool) || slices.Contains(tools, "default")
		}
	}
	return asks
}

func (f *claudeFacts) greeting(a claudeGreeting) {
	if f.version == "" {
		f.version = a.Version
	}
	if f.mode == "" {
		f.mode = a.Mode
	}
	if len(a.Commands) > 0 { // an empty list is also sent when there are some
		f.commands = a.Commands
	}
	f.models = a.Models
	f.account = usage.MaskEmail(a.Account.Email)
	f.plan = usage.PlanLabel("claude", strings.TrimPrefix(a.Account.Plan, "Claude "))
	switch {
	case a.Account.APIKey != "" && a.Account.APIKey != "none", a.Account.Token != "" && a.Account.Token != "none",
		a.Account.Email != "", a.Account.Plan != "":
		f.signIn = SignedIn
	case a.Account.Token == "none":
		f.signIn = SignedOut
	}
}

// line reads the facts of one line of output.
func (f *claudeFacts) line(n *claudeNative) {
	switch n.Type {
	case "system":
		if n.Mode != "" {
			f.mode = n.Mode
		}
		switch n.Subtype {
		case "init":
			if n.Version != "" {
				f.version = n.Version
			}
			f.named(n.Model)
			if n.Slash != nil {
				f.slash, f.terminal, f.skills, f.relisted = n.Slash, n.Terminal, n.Skills, false
			}
			if n.Tools != nil {
				tools := len(n.Tools)
				f.tools = &tools
				f.questions = slices.Contains(n.Tools, claudeQuestionTool)
			}
			if n.Servers != nil {
				f.servers = n.Servers
			}
			// A new turn begins; the helpers that ended belong to the last one.
			f.helpers = slices.DeleteFunc(f.helpers, func(h claudeHelper) bool { return h.State != HelperRunning })
		case "commands_changed":
			if n.Commands != nil {
				f.commands, f.relisted = n.Commands, true
			}
		case "task_started":
			h := f.helper(n.TaskCall, n.Task)
			if h == nil {
				f.helpers = append(f.helpers, claudeHelper{Helper: Helper{Call: n.TaskCall, State: HelperRunning}})
				h = &f.helpers[len(f.helpers)-1]
			}
			if h.Kind == "" && n.TaskType != "" {
				if h.Kind = HelperBackground; strings.HasSuffix(n.TaskType, "_agent") {
					h.Kind = HelperAgent
				}
			}
			h.task = n.Task
			if h.Name == "" {
				h.Name = OneLine(n.Description, 120)
			}
		case "task_notification":
			if h := f.helper(n.TaskCall, n.Task); h != nil {
				h.State = HelperFailed
				if n.Status == "completed" {
					h.State = HelperDone
				}
			}
		}
	case "assistant", "user":
		var m claudeMessage
		_ = json.Unmarshal(n.Message, &m)
		for _, b := range blocks(m.Content) {
			switch b.Type {
			case "tool_use":
				f.called(b)
			case "tool_result":
				f.returned(b, n.ToolResult)
			}
		}
	}
}

// reports is the event for a helper that worked in the background and has ended.
// The answer of any other one is the result of its call. It names no turn: the
// one that started the helper can be over.
func (f *claudeFacts) reports(n *claudeNative) *Event {
	if n.Type != "system" || n.Subtype != "task_notification" || strings.TrimSpace(n.Report) == "" {
		return nil
	}
	h := f.helper(n.TaskCall, n.Task)
	if h == nil || !h.background || h.Kind != HelperAgent || h.State != HelperRunning {
		return nil
	}
	name := h.Name
	if name == "" {
		name = "a helper"
	}
	return &Event{Kind: EventError, Text: "Report of " + name + ": " + n.Report, EventRecord: EventRecord{Note: NoteHelper}}
}

func (f *claudeFacts) helper(call, task string) *claudeHelper {
	i := slices.IndexFunc(f.helpers, func(h claudeHelper) bool {
		return call != "" && h.Call == call || task != "" && h.task == task
	})
	if i < 0 {
		return nil
	}
	return &f.helpers[i]
}

// called notes a tool call that starts a helper.
func (f *claudeFacts) called(b claudeBlock) {
	if b.Name != "Agent" && b.Name != "Task" {
		return
	}
	var in struct {
		Description string `json:"description"`
		Kind        string `json:"subagent_type"`
		Background  bool   `json:"run_in_background"`
	}
	_ = json.Unmarshal(b.Input, &in)
	name := OneLine(in.Description, 120)
	if name == "" {
		name = OneLine(in.Kind, 120)
	}
	if f.helper(b.ID, "") == nil {
		f.helpers = append(f.helpers, claudeHelper{background: in.Background, Helper: Helper{Name: name, State: HelperRunning, Call: b.ID, Kind: HelperAgent}})
	}
	f.calls[b.ID] = true
}

// returned takes in the result of such a call.
func (f *claudeFacts) returned(b claudeBlock, detail json.RawMessage) {
	if !f.calls[b.ToolUseID] {
		return
	}
	delete(f.calls, b.ToolUseID)
	var result struct {
		Status string `json:"status"`
		Async  bool   `json:"isAsync"`
	}
	_ = json.Unmarshal(detail, &result)
	h := f.helper(b.ToolUseID, "")
	switch {
	case h == nil || h.State != HelperRunning:
	case b.IsError:
		h.State = HelperFailed
	case h.background || result.Async || result.Status == "async_launched":
		// Only the launch is over. Its end is reported apart.
		h.background = true
	default:
		h.State = HelperDone
	}
}

// named takes the model Claude says it uses.
func (f *claudeFacts) named(model string) {
	if model == "" {
		return
	}
	if f.model = model; f.first == "" {
		f.first = model
	}
	if e := f.entry(f.chosen); e == nil || model != e.Value && model != e.Resolved {
		f.chosen = "" // the owner's pick is no longer in use
	}
}

// choose takes a pick that Claude accepted. resolved is the model it named, if
// it named one.
func (f *claudeFacts) choose(pick, resolved string) {
	f.chosen = pick
	if resolved == "" {
		resolved = pick
		if e := f.entry(pick); e != nil && e.Resolved != "" {
			resolved = e.Resolved
		}
	}
	if f.first == "" {
		f.first = "?" // whatever ran before was never named
	}
	f.named(resolved)
}

func (f *claudeFacts) entry(value string) *claudeModel {
	i := slices.IndexFunc(f.models, func(m claudeModel) bool { return value != "" && m.Value == value })
	if i < 0 {
		return nil
	}
	return &f.models[i]
}

// current is the entry of the list for the present model. Several can mean the
// same model: the owner's pick comes first and "default" last.
func (f *claudeFacts) current() *claudeModel {
	if e := f.entry(f.chosen); e != nil {
		return e
	}
	if e := f.entry(f.model); e != nil {
		return e
	}
	var found *claudeModel
	for i := range f.models {
		m := &f.models[i]
		if f.model != "" && m.Resolved == f.model && (found == nil || found.Value == "default") {
			found = m
		}
	}
	return found
}

// report builds a full report. Nothing in it is shared with a later one.
func (f *claudeFacts) report() Facts {
	out := Facts{CLIVersion: OneLine(f.version, 40), Account: f.account, Plan: f.plan, SignIn: f.signIn, Context: f.context, Commands: f.commandList()}
	if out.Commands != nil {
		out.ScreenOnly = f.screenCommands()
	}
	out.Tools = f.tools
	entry := f.current()
	out.Model.Current = OneLine(f.model, 120)
	out.Model.Exact = out.Model.Current
	if entry != nil {
		out.Model.Current = entry.Value
	}
	switch {
	case f.model == "":
	case f.chosen != "":
		out.Model.ChosenBy = ChosenByOwner
	case !f.ownModel && f.model == f.first:
		out.Model.ChosenBy = ChosenByDefault
	}
	if !f.off[claudeSetModel] {
		for _, m := range f.models {
			if m.Value != "" {
				out.Model.List = append(out.Model.List, ModelOption{ID: m.Value, Name: OneLine(m.Name, 80)})
			}
		}
	}
	if entry != nil && !f.off[claudeSetFlags] && !f.ownLevel {
		out.Level.List = append([]string{}, entry.Levels...)
		if slices.Contains(entry.Levels, f.level) {
			out.Level.Current = f.level
		}
	}
	out.Mode.Current = f.mode
	if f.mode != "" && !f.off[claudeSetMode] {
		out.Mode.List = claudeModes(entry != nil && entry.Auto != nil && *entry.Auto)
	}
	for _, h := range f.helpers {
		out.Helpers = append(out.Helpers, h.Helper)
	}
	// out.Steps stays unknown: with Marshal's launch the present models are not
	// offered a to-do tool. Where one is used, its calls are ordinary steps.
	if f.servers != nil {
		out.Servers = []ToolServer{}
	}
	for _, s := range f.servers {
		state := ServerUnknown
		switch s.Status {
		case "connected":
			state = ServerConnected
		case "failed":
			state = ServerFailed
		}
		out.Servers = append(out.Servers, ToolServer{Name: OneLine(s.Name, 80), State: state})
	}
	return out
}

// claudeModes are the modes Claude Code can change to while it runs. It does not
// list them itself. The one that skips every permission request is left out: it
// needs a launch of its own.
func claudeModes(auto bool) []ModeOption {
	modes := []ModeOption{
		{ID: "default", Name: "Manual", Meaning: "asks before it edits a file or runs a command"},
		{ID: "acceptEdits", Name: "Accept edits", Meaning: "edits files without asking"},
		{ID: "plan", Name: "Plan", Meaning: "reads and plans, changes nothing"},
	}
	if auto {
		modes = append(modes, ModeOption{ID: "auto", Name: "Auto", Meaning: "Claude decides what needs a question"})
	}
	return append(modes, ModeOption{ID: "dontAsk", Name: "Don't ask", Meaning: "refuses what is not already allowed"})
}

// screenCommands are the commands that need Claude's own screen.
func (f *claudeFacts) screenCommands() []string {
	if f.terminal == nil {
		return slices.Clone(claudeScreenCommands)
	}
	return slices.Clone(f.terminal)
}

// commandList is every command that works in a message. Those that need Claude's
// own screen, and internal ones, are left out.
//
// Claude sends two lists: one with descriptions, and one of plain names at the
// start of a turn, which alone tells skills and commands apart. A command keeps
// the name of the first list all the time. Until a turn started with it, its
// kind is unknown.
func (f *claudeFacts) commandList() []ProviderCommand {
	if f.slash == nil && f.commands == nil {
		return nil
	}
	exact, alias := map[string]claudeCommand{}, map[string]claudeCommand{}
	for _, c := range f.commands {
		exact[c.Name] = c
		for _, a := range c.Aliases {
			alias[a] = c
		}
	}
	started := map[string]bool{}
	for _, name := range f.slash {
		started[name] = true
	}
	// entry finds a command by a name of the second list.
	entry := func(name string) claudeCommand {
		if c, ok := exact[name]; ok {
			return c
		}
		c, ok := alias[name]
		if !ok || started[c.Name] { // the short name means another command
			c.Name = name
		}
		return c
	}
	names := func(list []string) map[string]bool {
		out := map[string]bool{}
		for _, name := range list {
			out[entry(name).Name] = true
		}
		return out
	}
	present := f.commands
	if f.slash != nil && !f.relisted {
		present = nil
		for _, name := range f.slash {
			present = append(present, entry(name))
		}
	}
	known, skills, screen := names(f.slash), names(f.skills), names(f.screenCommands())
	list := []ProviderCommand{}
	for _, c := range present {
		if c.Name == "" || strings.HasPrefix(c.Name, "__") || screen[c.Name] {
			continue
		}
		out := ProviderCommand{Name: OneLine(c.Name, 120), Description: OneLine(c.Description, 300)}
		switch {
		case skills[c.Name]:
			out.Kind = CommandSkill
		case known[c.Name]:
			out.Kind = CommandProvider
		}
		list = append(list, out)
	}
	return list
}

// claudeLimits are the limits of the account as the running process reports them
// during its turns. They cost no request.
type claudeLimits struct{ windows []usage.Window }

func (l *claudeLimits) merge(in map[string]claudeWindow, now time.Time) {
	for _, known := range []struct {
		key, label string
		length     time.Duration
	}{{"five_hour", "5h", 5 * time.Hour}, {"seven_day", "wk", 7 * 24 * time.Hour}} {
		w, ok := in[known.key]
		if !ok {
			continue
		}
		next, ok := usage.ClaudeWindow(known.label, w.Used, w.ResetsAt)
		if !ok {
			continue
		}
		next.Duration, next.ObservedAt, next.From = known.length, now, "claude session"
		if i := slices.IndexFunc(l.windows, func(o usage.Window) bool { return o.Label == known.label && o.LimitID == "" }); i >= 0 {
			l.windows[i] = next
		} else {
			l.windows = append(l.windows, next)
		}
	}
}

// verdict takes in what Claude says of the one limit that it applied last. A
// refusal is proof that the limit is used up, also when no window shows it: the
// weekly limit of a single model has none.
func (l *claudeLimits) verdict(kind, status string, resetsAt int64, model ModelFacts, now time.Time) {
	next := usage.Window{Label: "wk", Duration: 7 * 24 * time.Hour, ResetsAt: time.Unix(resetsAt, 0), ObservedAt: now, From: "claude session"}
	if kind == "five_hour" {
		next.Label, next.Duration = "5h", 5*time.Hour
	} else if name, ok := strings.CutPrefix(kind, "seven_day_"); ok {
		if !strings.Contains(strings.ToLower(model.Exact), name) {
			return // not a limit of the model that runs
		}
		next.LimitID, next.LimitModel = kind, model.Current
	} else if kind != "seven_day" {
		return
	}
	at := slices.IndexFunc(l.windows, func(o usage.Window) bool { return o.Label == next.Label && o.LimitID == next.LimitID })
	switch {
	case status == "rejected" && resetsAt > 0 && at >= 0:
		l.windows[at] = next
	case status == "rejected" && resetsAt > 0:
		l.windows = append(l.windows, next)
	case status != "rejected" && status != "" && at >= 0 && next.LimitID != "":
		l.windows = slices.Delete(l.windows, at, at+1) // it allows messages again
	}
}

func (l *claudeLimits) quota(now time.Time) usage.Quota {
	q := usage.Quota{Provider: "claude", ReadAt: now, Reason: usage.ReasonNotReported}
	for _, w := range l.windows {
		if w.LimitID != "" && w.ResetPassed(now) {
			continue // only a refusal showed it, so nothing is known now
		}
		q.Windows = append(q.Windows, w.At(now))
		if w.ObservedAt.After(q.AsOf) {
			q.AsOf = w.ObservedAt
		}
	}
	if len(q.Windows) > 0 {
		q.Known, q.Reason, q.From = true, "", "claude session"
		q.Stale = now.Sub(q.AsOf) >= usage.FreshFor
	}
	return q
}

// Limits returns what the running process has reported by itself.
func (d *ClaudeSession) Limits(ctx context.Context) (usage.Quota, error) {
	if err := ctx.Err(); err != nil {
		return usage.Quota{}, Refuse(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	g, err := d.usable()
	if err != nil {
		return usage.Quota{}, err
	}
	q := g.limits.quota(time.Now())
	q.Plan, q.Email = g.facts.plan, g.facts.account
	return q, nil
}

// claudeQuestions reads the questions of a permission request for the question
// tool. Claude always takes the owner's own words too.
func claudeQuestions(input json.RawMessage) []Question {
	var in struct {
		Questions []struct {
			Text     string `json:"question"`
			Header   string `json:"header"`
			Multiple bool   `json:"multiSelect"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var out []Question
	for i, q := range in.Questions {
		// Claude finds an answer by the text of its question.
		if q.Text == "" || slices.ContainsFunc(out, func(o Question) bool { return o.Text == q.Text }) {
			return nil
		}
		question := Question{ID: fmt.Sprint(i + 1), Header: q.Header, Text: q.Text, Multiple: q.Multiple, FreeText: true}
		for _, o := range q.Options {
			question.Options = append(question.Options, QuestionOption{Label: o.Label, Description: o.Description})
		}
		out = append(out, question)
	}
	return out
}

// Answer passes the owner's answers to a question of Claude.
func (d *ClaudeSession) Answer(ctx context.Context, ask PermissionAsk, answers []Answer) error {
	if err := ctx.Err(); err != nil {
		return Refuse(err)
	}
	return d.settle(ask, func(a claudeAsk) (Decision, error) {
		if err := CheckAnswers(a.questions, answers); err != nil {
			return Decision{}, err
		}
		byText := map[string]string{}
		for _, q := range a.questions {
			i := slices.IndexFunc(answers, func(x Answer) bool { return x.Question == q.ID })
			byText[q.Text] = strings.Join(answers[i].Values, ", ")
		}
		return Decision{Allow: true, Answers: byText}, nil
	})
}

// claudeAnswered adds the owner's answers to the input of the question tool. ok
// is false unless every answer belongs to a question of this very input.
func claudeAnswered(input json.RawMessage, answers map[string]string) (answered json.RawMessage, ok bool) {
	if len(answers) == 0 {
		return nil, false
	}
	questions := claudeQuestions(input)
	for text := range answers {
		if !slices.ContainsFunc(questions, func(q Question) bool { return q.Text == text }) {
			return nil, false
		}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil {
		return nil, false
	}
	fields["answers"], _ = json.Marshal(answers)
	answered, err := json.Marshal(fields)
	return answered, err == nil
}

var (
	_ Configurer = (*ClaudeSession)(nil)
	_ Answerer   = (*ClaudeSession)(nil)
)
