package played

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/engines/played/script"
	"github.com/Zen1th53/marshal/internal/engines/played/tools"
)

// toolWait is how long a tool of a server may take. The first question to the lookup
// tools can wait for the whole project to be read.
const toolWait = 2 * time.Minute

// refusal ends a reply with an error of the protocol.
type refusal struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    object `json:"data,omitempty"`
}

func (r *refusal) Error() string { return r.Message }

// turn is one reply on its way.
type turn struct {
	*Agent
	ctx                  context.Context
	random, said, result string
	count, parts         int
	usage                object
}

// play plays the reply to a message.
func (a *Agent) play(ctx context.Context, message string) (object, *refusal) {
	said, steps := a.script.Reply(message)
	t := &turn{Agent: a, ctx: ctx, random: signs(4), said: said, usage: object{}}
	var refused *refusal
	switch err := t.steps(steps); {
	case errors.As(err, &refused):
		return nil, refused
	case err != nil: // the user has stopped it
		return object{"stopReason": "cancelled", "usage": t.usage}, nil
	}
	return object{"stopReason": "end_turn", "usage": t.usage}, nil
}

// fill puts what is known into the places that a text of the script leaves for it.
func (t *turn) fill(text string) string {
	return strings.NewReplacer("{message}", t.said, "{result}", t.result, "{random}", t.random, "{n}", strconv.Itoa(t.count)).Replace(text)
}

func (t *turn) wait(d time.Duration) error {
	if t.stage.Faster > 0 {
		d /= time.Duration(t.stage.Faster)
	}
	select {
	case <-time.After(d):
		return t.ctx.Err()
	case <-t.ctx.Done():
		return t.ctx.Err()
	}
}

// next is a new ID for a part of the conversation.
func (t *turn) next(what string) string {
	t.parts++
	return what + "-" + t.random + "-" + strconv.Itoa(t.parts)
}

func (t *turn) steps(all []script.Step) error {
	for _, s := range all {
		if err := t.ctx.Err(); err != nil {
			return err
		}
		if err := t.step(s); err != nil {
			return err
		}
	}
	return nil
}

func (t *turn) step(s script.Step) error {
	switch s.Kind {
	case script.Say:
		return t.write("agent_message_chunk", s.Text)
	case script.Think:
		return t.write("agent_thought_chunk", s.Text)
	case script.Wait:
		return t.wait(s.For)
	case script.Read, script.Run, script.Edit, script.Use:
		return t.uses(s)
	case script.Call:
		return t.call(s)
	case script.Ask:
		return t.question(s)
	case script.Todo:
		entries := []object{}
		for _, e := range s.List {
			entries = append(entries, object{"content": t.fill(e.Text), "status": e.State, "priority": "medium"})
		}
		t.update("plan", object{"entries": entries})
	case script.Context:
		t.room(s.Room)
	case script.Usage:
		t.usage = object{"inputTokens": s.In, "outputTokens": s.Out, "cachedReadTokens": s.Kept}
	case script.Repeat:
		before := t.count
		defer func() { t.count = before }()
		for t.count = 1; t.count <= s.Times; t.count++ {
			if err := t.steps(s.Steps); err != nil {
				return err
			}
		}
	case script.Fail:
		return &refusal{Code: failed, Message: "Internal error", Data: object{"details": t.fill(s.Text)}}
	case script.Limit:
		if until, refused := t.stage.limited(s); refused {
			pool := s.Text
			if pool == "" {
				pool = "plan"
			}
			return &refusal{Code: limitReached, Message: "The limit is reached", Data: object{"poolId": pool, "resetsAt": until.Format(time.RFC3339)}}
		}
	}
	return nil
}

// write says a text piece by piece. A thought can be empty; it only says that the engine thinks.
func (t *turn) write(kind, text string) error {
	id := t.next("message")
	for _, piece := range pieces(t.fill(text)) {
		t.update(kind, object{"messageId": id, "content": object{"type": "text", "text": piece}})
		if err := t.wait(t.script.Speed); err != nil {
			return err
		}
	}
	return nil
}

// pieces cuts a text after every third gap between words. Put together they are the text.
func pieces(text string) (all []string) {
	from, gaps, gap := 0, 0, false
	for i, r := range text {
		if space := unicode.IsSpace(r); space != gap {
			if gap = space; !space {
				if gaps++; gaps == 3 {
					all, from, gaps = append(all, text[from:i]), i, 0
				}
			}
		}
	}
	return append(all, text[from:])
}

// permission asks whether a call may go on.
func (t *turn) permission(call object, reason string) (bool, error) {
	params := object{"toolCall": call, "options": []object{
		{"optionId": "yes", "name": "Yes", "kind": "allow_once"}, {"optionId": "no", "name": "No", "kind": "reject_once"}}}
	if reason != "" {
		params["_meta"] = object{"jetbrains": object{"air": object{"permission": object{"description": reason}}}}
	}
	raw, err := t.ask(t.ctx, "session/request_permission", params)
	if err != nil {
		return false, err
	}
	var in struct {
		Outcome struct {
			Option string `json:"optionId"`
		} `json:"outcome"`
	}
	_ = json.Unmarshal(raw, &in)
	return in.Outcome.Option == "yes", nil
}

// uses plays the use of a tool. Only an edit does what it says, and a read looks whether the
// file can be read.
func (t *turn) uses(s script.Step) error {
	text, body := t.fill(s.Text), t.fill(s.Body)
	path := filepath.Join(t.folder, filepath.FromSlash(text))
	call := object{"toolCallId": t.next("call"), "title": text, "status": "in_progress"}
	before, broken := "", ""
	commands, asks := t.asks()
	switch s.Kind {
	case script.Run:
		asks = commands
		call["kind"], call["rawInput"] = "execute", object{"command": text}
	case script.Read:
		call["kind"], call["rawInput"] = "read", object{"path": path}
		_, broken = t.file(text, nil)
	case script.Edit:
		if before, broken = t.file(text, nil); broken == notThere {
			broken = "" // then the edit makes it
		}
		call["kind"], call["rawInput"] = "edit", object{"path": path}
		call["content"] = []object{{"type": "diff", "path": path, "oldText": before, "newText": body}}
	default:
		call["kind"] = "other"
	}
	t.update("tool_call", call)
	end := func(status string, fields object) {
		fields["toolCallId"], fields["status"] = call["toolCallId"], status
		t.update("tool_call_update", fields)
	}
	because := func(why string) object {
		return object{"content": []object{{"type": "content", "content": object{"type": "text", "text": why}}}}
	}
	if s.Asks && asks || t.held && s.Kind == script.Edit {
		delete(call, "sessionUpdate")
		yes, err := t.permission(call, t.fill(s.Reason))
		if err != nil {
			return err
		}
		if !yes {
			end("failed", object{})
			return t.steps(s.No)
		}
	}
	pause := s.For / time.Duration(len(s.Print)+1)
	for _, line := range s.Print {
		if err := t.wait(pause); err != nil {
			return err
		}
		t.update("tool_call_update", object{"toolCallId": call["toolCallId"], "_meta": object{"terminal_output_delta": object{"data": t.fill(line) + "\n"}}})
	}
	if err := t.wait(pause); err != nil {
		return err
	}
	if s.Fails && broken == "" {
		broken = t.fill(s.Why)
	}
	if s.Kind == script.Edit && !s.Asks && broken == "" && t.reads() {
		broken = "In this mode it only reads."
	}
	if s.Kind == script.Edit && !s.Fails && broken == "" {
		now, why := t.file(text, nil)
		if why != "" && why != notThere || now != before {
			broken = "The file has changed in the meantime."
		} else {
			_, broken = t.file(text, []byte(body))
		}
	}
	switch {
	case s.Kind == script.Run && s.Fails:
		if broken != "" {
			t.update("tool_call_update", object{"toolCallId": call["toolCallId"], "_meta": object{"terminal_output_delta": object{"data": broken + "\n"}}})
		}
		end("failed", object{"rawOutput": object{"exit_code": 1}})
	case s.Fails || broken != "":
		end("failed", because(broken))
	case s.Kind == script.Run:
		end("completed", object{"rawOutput": object{"exit_code": 0}})
	default:
		end("completed", object{})
	}
	return t.steps(s.Yes)
}

const notThere = "The file is not there."

// file reads a file of the project folder, or writes it when there is something to write.
// It never leaves the folder, also not by a link. why is a sentence when it does not work.
func (t *turn) file(path string, write []byte) (text, why string) {
	root, err := os.OpenRoot(t.folder)
	if err != nil {
		return "", "The project folder cannot be opened."
	}
	defer root.Close()
	path = filepath.FromSlash(path)
	if write != nil {
		if root.MkdirAll(filepath.Dir(path), 0o755) != nil || root.WriteFile(path, write, 0o644) != nil {
			return "", "The file cannot be written."
		}
		return "", ""
	}
	data, err := root.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", notThere
	case err != nil:
		return "", "The file cannot be read."
	}
	return string(data), ""
}

// question asks the user and goes on with the steps of the answer.
func (t *turn) question(s script.Step) error {
	var options []object
	for i, c := range s.Choices {
		options = append(options, object{"const": strconv.Itoa(i), "title": t.fill(c.Name), "description": t.fill(c.About)})
	}
	raw, err := t.ask(t.ctx, "elicitation/create", object{"mode": "form", "message": t.fill(s.Text), "requestedSchema": object{
		"type": "object", "required": []string{"answer"}, "properties": object{"answer": object{"type": "string", "oneOf": options}}}})
	if err != nil {
		return err
	}
	var in struct {
		Action  string `json:"action"`
		Content struct {
			Answer string `json:"answer"`
		} `json:"content"`
	}
	_ = json.Unmarshal(raw, &in)
	if i, err := strconv.Atoi(in.Content.Answer); err == nil && in.Action == "accept" && i >= 0 && i < len(s.Choices) {
		return t.steps(s.Choices[i].Steps)
	}
	return t.steps(s.No)
}

// call uses a tool of one of the servers that Marshal gave the session.
func (t *turn) call(s script.Step) error {
	arguments := object{}
	for name, value := range s.Arguments {
		if text, ok := value.(string); ok {
			value = t.fill(text)
		}
		arguments[name] = value
	}
	name := "mcp__" + s.Server + "__" + s.Text
	call := object{"toolCallId": t.next("call"), "name": name, "title": name, "kind": "other", "status": "in_progress", "rawInput": arguments}
	t.update("tool_call", call)
	// What Marshal did not give is not asked about; it only fails.
	given := slices.ContainsFunc(t.servers, func(one server) bool { return one.Name == s.Server })
	if _, asks := t.asks(); asks && given {
		delete(call, "sessionUpdate")
		yes, err := t.permission(call, "")
		if err != nil {
			return err
		}
		if !yes {
			t.result = "It was not allowed."
			t.update("tool_call_update", object{"toolCallId": call["toolCallId"], "status": "failed"})
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(t.ctx, toolWait)
	defer cancel()
	text, broken := "", false
	client, err := t.client(ctx, s.Server)
	if err == nil {
		text, broken, err = client.Call(ctx, s.Text, arguments)
	}
	if t.ctx.Err() != nil {
		return t.ctx.Err()
	}
	if ctx.Err() != nil {
		err = errors.New("The tool did not answer in time.")
	}
	status := "completed"
	if err != nil {
		text = err.Error()
	}
	if err != nil || broken {
		status = "failed"
	}
	t.result = text
	t.update("tool_call_update", object{"toolCallId": call["toolCallId"], "status": status,
		"content": []object{{"type": "content", "content": object{"type": "text", "text": text}}}})
	return nil
}

// client is the connection to a tool server, which its first use starts.
func (t *turn) client(ctx context.Context, name string) (*tools.Client, error) {
	if client := t.clients[name]; client != nil {
		return client, nil
	}
	for _, s := range t.servers {
		if s.Name != name {
			continue
		}
		env := append([]string{}, t.env...)
		for _, v := range s.Env {
			env = append(env, v.Name+"="+v.Value) // of two with one name the last counts
		}
		process, err := t.stage.Start(s.Command, s.Args, t.folder, env)
		if err != nil {
			return nil, errors.New("The tool server " + name + " could not be started.")
		}
		client, err := tools.Open(ctx, process)
		if err != nil {
			return nil, err
		}
		t.clients[name] = client // Agent.Stop ends it, after this turn
		return client, nil
	}
	return nil, errors.New("Marshal gave no tool server " + name + " to this session.")
}
