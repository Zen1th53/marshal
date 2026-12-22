package driver

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// The workers' CLIs print one JSON event per line. This file says in words what
// such a line means: WorkerLine for the output view, WorkerActivity for the lane.

// workerEvent is a line that is a JSON object, nil for any other line.
func workerEvent(line string) map[string]any {
	var event map[string]any
	if !strings.HasPrefix(strings.TrimSpace(line), "{") || json.Unmarshal([]byte(line), &event) != nil {
		return nil
	}
	return event
}

func eventObject(v any, key string) map[string]any {
	m, _ := v.(map[string]any)
	o, _ := m[key].(map[string]any)
	return o
}

func eventText(m map[string]any, key string) string { s, _ := m[key].(string); return s }

func eventList(m map[string]any, key string) (list []map[string]any) {
	values, _ := m[key].([]any)
	for _, v := range values {
		if o, _ := v.(map[string]any); o != nil {
			list = append(list, o)
		}
	}
	return list
}

func firstText(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if s := eventText(m, key); s != "" {
			return s
		}
	}
	return ""
}

// maskEventText masks once more what was masked in the line: the escapes of
// JSON can hide a value.
func maskEventText(s string) string {
	return strings.TrimSpace(redaction.RedactAll(redaction.Private(s)))
}

// agyTool is the tool and the input of an Antigravity step, "" for a step that
// is the owner's or the model's text.
func agyTool(update map[string]any) (string, map[string]any) {
	name := eventText(update, "step_type")
	if name == "" || name == "user_input" || name == "agent_response" {
		return "", nil
	}
	if tool := eventText(update, "tool_name"); tool != "" {
		name = tool
	}
	input := eventObject(eventObject(update, "tool_info"), "parameters")
	if input == nil {
		input = update
	}
	return name, input
}

// WorkerLine is one line of a worker as a person reads it. What is not known
// here is shown as it is.
func WorkerLine(line string) []string {
	event := workerEvent(line)
	if event == nil {
		return []string{line}
	}
	var out []string
	say := func(s string) {
		if s = maskEventText(s); s != "" {
			out = append(out, strings.Split(s, "\n")...)
		}
	}
	step := func(name string, input any) {
		fields, _ := input.(map[string]any)
		detail := firstText(fields, "command", "CommandLine", "file_path", "filePath", "path", "pattern", "query", "url", "description")
		say("> " + strings.Join(strings.Fields(name+" "+detail), " "))
	}
	part := eventObject(event, "part")
	switch kind := eventText(event, "type"); {
	case kind == "assistant":
		for _, b := range eventList(eventObject(event, "message"), "content") {
			switch eventText(b, "type") {
			case "text":
				say(eventText(b, "text"))
			case "tool_use":
				step(eventText(b, "name"), b["input"])
			}
		}
	case kind == "item.completed" && eventObject(event, "item") != nil:
		item := eventObject(event, "item")
		switch eventText(item, "type") {
		case "agent_message":
			say(eventText(item, "text"))
		case "command_execution":
			step("run", item)
			if code, ok := item["exit_code"].(float64); ok && code != 0 {
				say(fmt.Sprintf("  exit code %d", int(code)))
			}
		case "error":
			say(codexNotice(eventText(item, "message")))
		case "reasoning":
		default:
			step(strings.ReplaceAll(eventText(item, "type"), "_", " "), item)
		}
	case kind == "text" && part != nil:
		say(eventText(part, "text"))
	case kind == "tool_use" && part != nil:
		step(eventText(part, "tool"), eventObject(part, "state")["input"])
	case kind == "error":
		message := eventText(event, "message")
		if message == "" {
			message = eventText(eventObject(event, "error"), "message")
		}
		say("Error: " + message)
	case kind == "result":
		if failed, _ := event["is_error"].(bool); failed {
			say("Error: " + eventText(event, "result"))
		} else {
			say(eventText(event, "result"))
		}
	case eventText(event, "event") == "step_update":
		update := eventObject(event, "step_update")
		if eventText(update, "state") != "DONE" {
			return nil
		}
		if name, input := agyTool(update); name != "" {
			step(name, input)
		}
	case eventText(event, "event") == "result":
		say(eventText(eventObject(event, "result"), "response"))
	case kind == "system", kind == "user", strings.HasPrefix(kind, "thread."), strings.HasPrefix(kind, "turn."),
		strings.HasPrefix(kind, "item."), strings.HasPrefix(kind, "step_"), kind == "rate_limit_event", kind == "stream_event", eventText(event, "event") != "":
		// The provider's own bookkeeping, and results of tools.
	default:
		return []string{line}
	}
	return out
}

var codexRerouted = regexp.MustCompile(`^model rerouted: (\S+) -> (\S+)(?: \(.*\))?$`)

// codexNotice is what Codex says about itself in the middle of its work.
func codexNotice(message string) string {
	if message = strings.TrimSpace(message); message == "" {
		return ""
	}
	if m := codexRerouted.FindStringSubmatch(message); m != nil {
		return "Codex changed the model: " + m[1] + " → " + m[2]
	}
	return "Codex: " + message
}

// laneTextMax is the longest text of a lane, in characters.
const laneTextMax = 120

// laneLine is s masked, on one line and not too long.
func laneLine(s string) string {
	s = strings.Join(strings.Fields(maskEventText(s)), " ")
	if r := []rune(s); len(r) > laneTextMax {
		s = strings.TrimSpace(string(r[:laneTextMax-1])) + "…"
	}
	return s
}

// The shell a CLI wraps a command in, and the step into the worktree before it.
var (
	shellWrapper = regexp.MustCompile(`(?s)^(?:/\S*/)?(?:ba|z|da)?sh -l?c (.+)$`)
	enterFolder  = regexp.MustCompile(`^cd (?:'[^']*'|"[^"]*"|[^\s;&|]+) && `)
)

func plainCommand(command string) string {
	command = strings.TrimSpace(command)
	if m := shellWrapper.FindStringSubmatch(command); m != nil {
		inner := strings.TrimSpace(m[1])
		if n := len(inner); n > 1 && inner[0] == inner[n-1] {
			switch inner[0] {
			case '\'':
				inner = strings.NewReplacer(`'\''`, `'`, `'"'"'`, `'`).Replace(inner[1 : n-1])
			case '"':
				inner = strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\$`, `$`).Replace(inner[1 : n-1])
			}
		}
		command = inner
	}
	return enterFolder.ReplaceAllString(command, "")
}

// workerStep is one tool call of a worker.
type workerStep struct {
	id      string
	verb    string // "running", and past what it is once it is over
	past    string
	object  string
	command bool
	since   time.Time
}

func (s workerStep) words(verb string) string { return laneLine(verb + " " + s.object) }

// toolStep is the step of a tool, by the names that the CLIs give their tools.
func toolStep(name string, input map[string]any) workerStep {
	file := func() string {
		p := strings.ReplaceAll(firstText(input, "file_path", "filePath", "notebook_path", "path", "Path", "TargetFile", "AbsolutePath"), `\`, "/")
		if p == "" {
			return "a file"
		}
		return path.Base(p)
	}
	switch strings.ToLower(name) {
	case "bash", "shell", "run_command", "command_execution":
		command := plainCommand(firstText(input, "command", "CommandLine"))
		if command == "" {
			command = "a command"
		}
		return workerStep{verb: "running", past: "ran", object: command, command: true}
	case "edit", "multiedit", "write", "notebookedit", "apply_patch", "patch", "write_file", "write_to_file", "edit_file", "replace_file_content", "multi_replace_file_content", "sed_file", "notebook_edit":
		return workerStep{verb: "editing", past: "edited", object: file()}
	case "read", "view_file", "read_file":
		return workerStep{verb: "reading", past: "read", object: file()}
	case "grep", "glob", "grep_search", "find_by_name", "ls", "list", "list_dir":
		what := firstText(input, "pattern", "Query", "query", "Pattern")
		if what == "" {
			what = "the files"
		}
		return workerStep{verb: "searching", past: "searched", object: what}
	case "websearch", "web_search", "search_web":
		return workerStep{verb: "searching", past: "searched", object: "the web"}
	case "webfetch", "read_url_content":
		return workerStep{verb: "reading", past: "read", object: "a web page"}
	case "task", "agent":
		return workerStep{verb: "running", past: "ran", object: "a sub-agent"}
	case "":
		return workerStep{verb: "using", past: "used", object: "a tool"}
	}
	return workerStep{verb: "using", past: "used", object: strings.ReplaceAll(name, "_", " ")}
}

// WorkerActivity follows the output of one worker process and knows what the
// worker does now. The zero value is ready; it may be read while it is fed.
type WorkerActivity struct {
	mu    sync.Mutex
	steps []workerStep // the running ones, oldest first
	past  string       // a step that was reported only when it was over
	last  time.Time    // when the worker printed its last line

	todoDone, todoTotal int
	todoNow             string

	helpers map[string]bool   // by the call or the agent's ID
	tasks   map[string]string // Claude's task IDs to their calls

	notice  string // stays until the next one
	retry   string // goes with the next sign of progress
	retryAt time.Time
}

// Reset forgets everything: another process starts.
func (a *WorkerActivity) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.steps, a.past, a.last = nil, "", time.Time{}
	a.todoDone, a.todoTotal, a.todoNow = 0, 0, ""
	a.helpers, a.tasks = nil, nil
	a.notice, a.retry, a.retryAt = "", "", time.Time{}
}

// Now is the activity at now.
func (a *WorkerActivity) Now(now time.Time) marshal.LaneActivity {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := marshal.LaneActivity{Doing: a.past, TodoDone: a.todoDone, TodoTotal: a.todoTotal, TodoNow: a.todoNow, Helpers: len(a.helpers), Notice: a.notice}
	if a.retry != "" {
		out.Notice = a.retry
	}
	if !a.retryAt.IsZero() {
		at := a.retryAt
		out.RetryAt = &at
	}
	if n := len(a.steps); n > 0 {
		step := a.steps[n-1]
		out.Doing, out.DoingSince = step.words(step.verb), &step.since
		out.MayWaitForInput = step.command && now.Sub(step.since) >= marshal.InputHintAfter && now.Sub(a.last) >= marshal.InputHintAfter
	}
	return out
}

func (a *WorkerActivity) begin(id string, step workerStep, at time.Time) {
	if slices.ContainsFunc(a.steps, func(s workerStep) bool { return s.id == id }) {
		return
	}
	step.id, step.since, a.past = id, at, ""
	a.steps = append(a.steps, step)
}

// finish ends a step. One whose start was not reported is shown as done.
func (a *WorkerActivity) finish(id string, step workerStep) {
	i := slices.IndexFunc(a.steps, func(s workerStep) bool { return s.id == id })
	if i >= 0 {
		a.steps = slices.Delete(a.steps, i, i+1)
	} else if step.past != "" {
		a.past = step.words(step.past)
	}
}

func (a *WorkerActivity) helper(id string, runs bool) {
	switch {
	case id == "":
	case !runs:
		delete(a.helpers, id)
	default:
		if a.helpers == nil {
			a.helpers = map[string]bool{}
		}
		a.helpers[id] = true
	}
}

// todos takes the whole list as the worker reported it. now is the entry it
// works on, or "" for the first one that is not done.
func (a *WorkerActivity) todos(done []bool, texts []string, now string) {
	a.todoDone, a.todoTotal, a.todoNow = 0, len(done), ""
	for i := range done {
		if done[i] {
			a.todoDone++
		} else if now == "" {
			now = texts[i]
		}
	}
	a.todoNow = laneLine(now)
}

// Line takes the next line of output, printed at the given time.
func (a *WorkerActivity) Line(line string, at time.Time) {
	event := workerEvent(line)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.last = at
	kind := eventText(event, "type")
	switch {
	case event == nil:
	case strings.HasPrefix(kind, "item."):
		a.progress()
		a.codexItem(strings.TrimPrefix(kind, "item."), eventObject(event, "item"), at)
	case kind == "error":
		// A final error ends the process, so one that is seen is being retried
		// or is only told.
		message := eventText(event, "message")
		if message == "" {
			if text := laneLine(eventText(eventObject(event, "error"), "message")); text != "" {
				a.notice = text
			}
		} else if strings.Contains(strings.ToLower(message), "reconnecting") {
			a.retry, a.retryAt = laneLine("Codex tries again: "+message), time.Time{}
		} else {
			a.notice = laneLine(codexNotice(message))
		}
	case kind == "system":
		a.claudeSystem(event, at)
	case kind == "assistant":
		a.progress()
		for _, b := range eventList(eventObject(event, "message"), "content") {
			if eventText(b, "type") == "tool_use" {
				a.claudeCall(eventText(b, "id"), eventText(b, "name"), eventObject(b, "input"), eventText(event, "parent_tool_use_id") != "", at)
			}
		}
	case kind == "user":
		a.progress()
		for _, b := range eventList(eventObject(event, "message"), "content") {
			if eventText(b, "type") != "tool_result" {
				continue
			}
			id := eventText(b, "tool_use_id")
			a.finish(id, workerStep{})
			// A sub-agent in the background only started; its end is told apart.
			result := eventObject(event, "tool_use_result")
			if async, _ := result["isAsync"].(bool); !async && eventText(result, "status") != "async_launched" {
				a.helper(id, false)
			}
		}
	case kind == "tool_use" && eventObject(event, "part") != nil:
		// OpenCode reports a tool when it is over.
		a.progress()
		part := eventObject(event, "part")
		a.finish("", toolStep(eventText(part, "tool"), eventObject(eventObject(part, "state"), "input")))
	case eventText(event, "event") == "step_update":
		a.progress()
		update := eventObject(event, "step_update")
		name, input := agyTool(update)
		if name == "" {
			return
		}
		id := fmt.Sprint(update["step_index"])
		if eventText(update, "state") == "ACTIVE" {
			a.begin(id, toolStep(name, input), at)
		} else {
			a.finish(id, toolStep(name, input))
		}
	case kind == "result", kind == "turn.completed", kind == "turn.failed", eventText(event, "event") == "result":
		a.progress()
		a.steps = nil
	case kind == "stream_event", kind == "text":
		a.progress()
	}
}

// progress is a sign that the provider went on.
func (a *WorkerActivity) progress() { a.past, a.retry, a.retryAt = "", "", time.Time{} }

func (a *WorkerActivity) codexItem(phase string, item map[string]any, at time.Time) {
	id := eventText(item, "id")
	var step workerStep
	switch kind := eventText(item, "type"); kind {
	case "command_execution":
		step = toolStep(kind, item)
	case "file_change":
		changes := eventList(item, "changes")
		if len(changes) == 0 {
			return
		}
		step = toolStep("edit", changes[0])
		if n := len(changes) - 1; n > 0 {
			step.object += fmt.Sprintf(" and %d more", n)
		}
	case "mcp_tool_call":
		step = workerStep{verb: "using", past: "used", object: eventText(item, "server") + " " + eventText(item, "tool")}
	case "web_search":
		step = toolStep(kind, nil)
	case "todo_list":
		var done []bool
		var texts []string
		for _, entry := range eventList(item, "items") {
			over, _ := entry["completed"].(bool)
			done, texts = append(done, over), append(texts, eventText(entry, "text"))
		}
		a.todos(done, texts, "")
		return
	case "collab_tool_call":
		for agent, state := range eventObject(item, "agents_states") {
			s, _ := state.(map[string]any)
			status := eventText(s, "status")
			a.helper(agent, status == "running" || status == "pending_init")
		}
		return
	case "error":
		if text := laneLine(codexNotice(eventText(item, "message"))); text != "" {
			// A warning does not take the place of another model.
			if !strings.HasPrefix(a.notice, "Codex changed the model") || strings.HasPrefix(text, "Codex changed the model") {
				a.notice = text
			}
		}
		return
	default:
		return
	}
	switch phase {
	case "started":
		a.begin(id, step, at)
	case "completed":
		a.finish(id, step)
	}
}

func (a *WorkerActivity) claudeCall(id, name string, input map[string]any, nested bool, at time.Time) {
	switch name {
	case "TodoWrite":
		if nested {
			return // the list of a sub-agent
		}
		var done []bool
		var texts []string
		now := ""
		for _, entry := range eventList(input, "todos") {
			status := eventText(entry, "status")
			if status == "in_progress" && now == "" {
				now = eventText(entry, "content")
			}
			done, texts = append(done, status == "completed"), append(texts, eventText(entry, "content"))
		}
		a.todos(done, texts, now)
		return
	case "Task", "Agent":
		a.helper(id, true)
	}
	a.begin(id, toolStep(name, input), at)
}

func (a *WorkerActivity) claudeSystem(event map[string]any, at time.Time) {
	switch eventText(event, "subtype") {
	case "task_started":
		if a.tasks == nil {
			a.tasks = map[string]string{}
		}
		a.tasks[eventText(event, "task_id")] = eventText(event, "tool_use_id")
	case "task_notification":
		id := eventText(event, "tool_use_id")
		if id == "" {
			id = a.tasks[eventText(event, "task_id")]
		}
		a.helper(id, false)
		maps.DeleteFunc(a.tasks, func(_, call string) bool { return call == id })
	case "api_retry":
		a.retry, a.retryAt = "Claude tries again", time.Time{}
		if why := laneLine(strings.ReplaceAll(eventText(event, "error"), "_", " ")); why != "" {
			a.retry = "Claude: " + why
		}
		if ms, ok := event["retry_delay_ms"].(float64); ok && ms > 0 && ms < 24*3600*1000 {
			a.retryAt = at.Add(time.Duration(ms) * time.Millisecond)
		}
	}
}
