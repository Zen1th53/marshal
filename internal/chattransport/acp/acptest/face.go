package acptest

import (
	"fmt"
	"maps"
	"strings"
	"time"
)

type object = map[string]any

// choice is one value of a session option.
type choice struct{ value, name, about string }

// face is what differs between the two adapters.
type face struct {
	pkg, version, title string
	level               string // the ID of the option for the thinking level
	models              []choice
	levels              []choice
	noLevels            string // a model without levels
	firstLevel          string
	modes               []choice
	firstMode           string
	commands            []choice
	account             Account
	quota               Quota
	usage               Usage
}

var faces = map[string]face{
	Claude: {
		pkg: "@agentclientprotocol/claude-agent-acp", version: "0.119.2", title: "Claude Agent",
		level: "effort",
		models: []choice{
			{"default", "Default (recommended)", "The model of the plan"}, {"opus", "Opus", "For complex work"},
			{"sonnet", "Sonnet", "For everyday work"}, {"haiku", "Haiku", "For quick answers"}, {"fable", "Fable", "For the hardest work"},
		},
		levels:   []choice{{"default", "Default", ""}, {"low", "Low", ""}, {"medium", "Medium", ""}, {"high", "High", ""}},
		noLevels: "haiku", firstLevel: "default",
		modes: []choice{
			{"default", "Manual", "Always ask before making changes"}, {"acceptEdits", "Accept edits", "Automatically accept all file edits"},
			{"plan", "Plan", "Create a plan before making changes"}, {"auto", "Auto", "Claude handles permission decisions"},
			{"bypassPermissions", "Bypass permissions", "Accepts all permissions"},
		},
		firstMode: "auto",
		commands:  []choice{{"compact", "", "Shorten the conversation"}, {"review", "", "Review the changes"}},
		account:   Account{Email: "owner@example.com", Plan: "max"},
		quota: Quota{FiveHour: &Window{Used: 42, ResetsIn: Duration(2 * time.Hour)},
			Week: &Window{Used: 17, ResetsIn: Duration(72 * time.Hour)}},
		usage: Usage{Input: 12, Output: 340, CacheRead: 21000, CacheWrite: 800, Context: 22152, Window: 1000000},
	},
	Codex: {
		pkg: "@agentclientprotocol/codex-acp", version: "2.17.0", title: "Codex",
		level: "reasoning_effort",
		models: []choice{
			{"gpt-5.5-codex", "5.5 Codex", "For coding"}, {"gpt-5.5", "5.5", "For general work"}, {"gpt-5.5-nano", "5.5 Nano", "For quick answers"},
		},
		levels:   []choice{{"low", "Low", "Quick"}, {"medium", "Medium", "Balanced"}, {"high", "High", "Thorough"}, {"xhigh", "Xhigh", "Longest"}},
		noLevels: "gpt-5.5-nano", firstLevel: "medium",
		modes: []choice{
			{"read-only", "Read-only", "Requires approval to edit files and access the internet."},
			{"workspace-write", "Workspace access", "Edit workspace files; ask before writing outside the workspace or accessing the network."},
			{"agent", "Auto review", "Only ask for actions detected as potentially unsafe"},
			{"agent-full-access", "Full access", "Unrestricted access to the internet and any file on your computer"},
		},
		firstMode: "agent",
		commands:  []choice{{"compact", "", "Shorten the conversation"}, {"status", "", "Show the session"}},
		account:   Account{Email: "owner@example.com", Plan: "plus"},
		quota: Quota{FiveHour: &Window{Used: 42, ResetsIn: Duration(2 * time.Hour)},
			Week: &Window{Used: 17, ResetsIn: Duration(72 * time.Hour)}},
		usage: Usage{Input: 900, Output: 210, CacheRead: 18000, Context: 19110, Window: 272000},
	},
}

// Package is the npm name of an adapter and the version the stand-in copies.
func Package(name string) (pkg, version string, err error) {
	f, ok := faces[name]
	if !ok {
		return "", "", fmt.Errorf("no adapter is named %q; there are %s and %s", name, Claude, Codex)
	}
	return f.pkg, f.version, nil
}

func (a *agent) greeting() object {
	without := map[string]bool{}
	for _, name := range a.Scenario.Without {
		without[name] = true
	}
	session := object{"close": object{}, "delete": object{}, "list": object{}, "options": object{}, "systemPrompt": object{}, "title": object{}}
	for name, field := range map[string]string{"resume": "resume", "fork": "fork", "folders": "additionalDirectories"} {
		if !without[name] {
			session[field] = object{}
		}
	}
	can := object{
		"loadSession":         !without["load"],
		"promptCapabilities":  object{"image": !without["pictures"], "embeddedContext": !without["files"]},
		"mcpCapabilities":     object{"http": true, "sse": a.Face == Claude, "acp": true},
		"auth":                object{"logout": object{}, "status": object{}},
		"providers":           object{},
		"sessionCapabilities": session,
		"_meta":               object{"authStatus": object{}},
	}
	if a.Face == Claude {
		session["status"] = object{}
		session["systemPrompt"] = object{"mode": object{"override": object{}}}
		can["_meta"].(object)["claudeCode"] = object{"promptQueueing": true}
	} else {
		session["_meta"] = object{"ephemeral": object{}}
	}
	if !without["quota"] {
		can["quota"] = object{}
	}
	meta := object{}
	if !without["steering"] {
		meta["steering"] = object{"supported": true}
	}
	protocol := a.Scenario.Protocol
	if protocol == 0 {
		protocol = 1
	}
	// The Claude adapter names no way to sign in to a client that does not
	// offer it a terminal. The Codex adapter always names this one.
	methods := []object{}
	if a.Face == Codex {
		methods = append(methods, object{"id": "api-key", "name": "API key"})
	}
	return object{
		"protocolVersion":   protocol,
		"agentInfo":         object{"name": a.face.pkg, "title": a.face.title, "version": a.Version},
		"agentCapabilities": can,
		"authMethods":       methods,
		"_meta":             meta,
	}
}

func named(list []choice, id string) []object {
	out := []object{}
	for _, c := range list {
		o := object{"name": c.name}
		o[id] = c.value // a command has only this name
		if c.about != "" {
			o["description"] = c.about
		}
		out = append(out, o)
	}
	return out
}

func has(list []choice, value string) bool {
	for _, c := range list {
		if c.value == value {
			return true
		}
	}
	return false
}

// options are the settings of a session as every reply and update names them.
func (a *agent) options(s *session) []object {
	pick := func(id, name, category, now string, list []choice) object {
		return object{"id": id, "name": name, "category": category, "type": "select", "currentValue": now, "options": named(list, "value")}
	}
	list := []object{pick("model", "Model", "model", s.Model, a.face.models)}
	if s.Level != "" {
		list = append(list, pick(a.face.level, "Thinking", "thought_level", s.Level, a.face.levels))
	}
	if a.Face == Codex {
		list = append(list, pick("fast-mode", "Speed", "speed", "off", []choice{{"off", "Standard", ""}, {"fast", "Fast", ""}}))
	}
	return append(list, pick("mode", "Mode", "mode", s.Mode, a.face.modes))
}

func (a *agent) opened(s *session) object {
	return object{
		"modes":         object{"currentModeId": s.Mode, "availableModes": named(a.face.modes, "id")},
		"configOptions": a.options(s),
	}
}

func clock(in Duration) string { return at(in).Format(time.RFC3339) }

func at(in Duration) time.Time { return time.Now().Add(time.Duration(in)).UTC().Truncate(time.Second) }

// limits are the names each adapter gives to a limit.
func (a *agent) limit(week bool) (pool, meter, label, window string) {
	switch {
	case a.Face == Claude && week:
		return "plan", "seven_day", "Weekly limit", "P7D"
	case a.Face == Claude:
		return "plan", "five_hour", "5-hour limit", "PT5H"
	case week:
		return "codex", "secondary", "weekly limit", "P7D"
	}
	return "codex", "primary", "5h limit", "PT5H"
}

// pools is the whole report about the account's limits.
func (a *agent) pools(q Quota) object {
	meters := []object{}
	state := "available"
	for _, w := range []struct {
		week bool
		*Window
	}{{false, q.FiveHour}, {true, q.Week}} {
		if w.Window == nil {
			continue
		}
		_, id, label, length := a.limit(w.week)
		m := object{"meterId": id, "label": label, "usedPercent": w.Used, "window": length}
		if w.ResetsIn > 0 {
			m["resetsAt"] = clock(w.ResetsIn)
		}
		if w.Used >= 100 {
			m["status"], state = "exceeded", "exhausted"
		}
		meters = append(meters, m)
	}
	if len(meters) == 0 {
		return object{"pools": []object{}}
	}
	id, _, _, _ := a.limit(false)
	label := "Codex"
	if a.Face == Claude {
		label = "Plan usage"
	}
	return object{"pools": []object{{"poolId": id, "label": label, "state": state, "meters": meters}}}
}

// usedUp is the refusal of a message because a limit is reached.
func (a *agent) usedUp(l Limit) *Error {
	pool, meter, _, _ := a.limit(l.Week)
	data := object{"poolId": pool, "meterId": meter}
	if l.ResetsIn > 0 {
		data["resetsAt"] = clock(l.ResetsIn)
	}
	message := "You've hit your usage limit."
	if a.Face == Claude {
		message = "You've hit your limit"
		about := object{"status": "rejected", "rateLimitType": meter}
		if l.ResetsIn > 0 {
			about["resetsAt"] = at(l.ResetsIn).Unix()
		}
		data["errorKind"], data["rateLimit"] = "rate_limit", about
	}
	return &Error{Code: -32003, Message: message, Data: data}
}

// identity is the account in the two forms that both adapters send: the older
// notification and the one of the protocol.
func (a *agent) identity(who Account) (older, status object) {
	if who.SignedOut {
		return object{"authStatus": object{"kind": "none", "label": "Not logged in"}}, object{"state": "unauthenticated"}
	}
	product := "ChatGPT"
	if a.Face == Claude {
		product = "Claude"
	}
	label, account := product, object{}
	if who.Plan != "" {
		label += " " + strings.ToUpper(who.Plan[:1]) + who.Plan[1:]
		account["plan"] = who.Plan
	}
	now := object{"label": label, "active": true}
	if who.Email != "" {
		account["email"], now["email"] = who.Email, who.Email
	}
	if a.Face == Claude {
		now["_meta"] = object{"claudeCode": object{"kind": "account", "plan": who.Plan}}
	}
	return object{"authStatus": object{"kind": "account", "label": label, "account": account}},
		object{"state": "authenticated", "accounts": []object{now}}
}

// toolCall is the first report of a call.
func (a *agent) toolCall(id string, t Tool) object {
	input := t.Input
	if input == nil {
		input = object{}
	}
	kind := map[string]string{
		"Bash": "execute", "Read": "read", "Grep": "search", "Glob": "search", "Write": "edit", "Edit": "edit", "WebFetch": "fetch", "Agent": "think",
		"exec_command": "execute", "apply_patch": "edit",
	}[t.Name]
	if kind == "" {
		kind = "other"
	}
	title := t.Name
	for _, field := range []string{"command", "file_path", "description"} {
		if text, ok := input[field].(string); ok {
			title = text
			break
		}
	}
	call := object{"toolCallId": id, "kind": kind, "title": title, "status": "pending", "rawInput": input}
	switch {
	case a.Face == Claude:
		name := t.Name
		if t.Server != "" {
			name = "mcp__" + t.Server + "__" + t.Name
			call["title"] = name
		}
		call["name"], call["_meta"] = name, object{"claudeCode": object{"toolName": name}}
		if kind == "edit" {
			path, change := t.change()
			call["title"], call["locations"], call["content"] = t.Name+" "+path, []object{{"path": path}}, []object{change}
		}
	case t.Server != "":
		call["kind"], call["title"] = "execute", t.Server+": "+t.Name
		call["rawInput"] = object{"server": t.Server, "tool": t.Name, "arguments": input}
		call["_meta"] = object{"is_mcp_tool_call": true}
	case kind == "edit":
		// A change of files has no input at all, only its diff.
		delete(call, "rawInput")
		path, change := t.change()
		call["title"], call["status"], call["locations"], call["content"] = "Editing files", "in_progress", []object{{"path": path}}, []object{change}
	case kind == "execute":
		if t.Name == "exec_command" {
			call["name"] = t.Name // the only name of its own that this adapter gives
		}
		call["status"], call["content"] = "in_progress", []object{{"type": "terminal", "terminalId": id}}
		call["_meta"] = object{"terminal_info": object{"cwd": a.home, "terminal_id": id}}
	}
	return call
}

// begun is a call of Claude Code as it is first reported: the model still writes
// the input, so there is none yet, and the title says nothing.
func begun(call object) object {
	first := object{"toolCallId": call["toolCallId"], "name": call["name"], "kind": call["kind"], "status": "pending", "_meta": call["_meta"],
		"rawInput": object{}, "content": []object{}, "title": call["name"]}
	switch call["name"] {
	case "Bash":
		first["title"] = "Terminal"
	case "Read":
		first["title"] = "Read File"
	case "Write":
		first["title"] = "Preparing file…"
	}
	return first
}

// refined is the report that follows when the input is complete.
func refined(call object) object {
	next := maps.Clone(call)
	delete(next, "status")
	delete(next, "name")
	return next
}

// fenced is how Claude Code's adapter marks what a command printed and every
// failure.
func fenced(text, info string) string {
	if text = strings.TrimRight(text, "\n"); text == "" {
		return ""
	}
	return "```" + info + "\n" + text + "\n```"
}

// change is the diff of a tool that changes a file, from the input that the
// scenario gives it.
func (t Tool) change() (path string, diff object) {
	text := func(names ...string) (string, bool) {
		for _, name := range names {
			if s, ok := t.Input[name].(string); ok {
				return s, true
			}
		}
		return "", false
	}
	path, _ = text("file_path", "path")
	now, _ := text("new_string", "content")
	old, had := text("old_string")
	diff = object{"type": "diff", "path": path, "oldText": nil, "newText": now, "_meta": object{"kind": "add"}}
	if had {
		diff["oldText"], diff["_meta"] = old, object{"kind": "update"}
	}
	return path, diff
}

// request is the call as the request for a permission names it.
func (a *agent) request(id string, call object) object {
	if a.Face == Codex && call["kind"] == "edit" {
		return object{"toolCallId": id, "title": "Edit files", "kind": "edit", "status": "pending", "locations": call["locations"]}
	}
	return call
}

// result is the end of a call.
func (a *agent) result(id, status, text string, call object) object {
	done := object{"toolCallId": id, "status": status}
	about, _ := call["_meta"].(object)
	switch {
	case a.Face == Codex && call["kind"] == "edit":
		done["kind"], done["locations"] = "edit", call["locations"]
		return done
	case about["terminal_info"] != nil:
		var code any = 0
		switch {
		case status == "failed" && text == "":
			code = nil // it never ran
		case status == "failed":
			code = 1
		}
		meta := object{"terminal_exit": object{"exit_code": code, "signal": nil, "terminal_id": id}}
		if text != "" {
			meta["terminal_output_delta"] = object{"data": text, "terminal_id": id}
		}
		done["_meta"] = meta
		return done
	case about != nil:
		done["_meta"] = about
		if status == "failed" {
			text = fenced(text, "")
		} else if call["name"] == "Bash" {
			text = fenced(text, "console")
		}
	}
	done["content"] = []object{{"type": "content", "content": object{"type": "text", "text": text}}}
	return done
}

// permissions are the answers a request offers.
func (a *agent) permissions(t Tool) []object {
	option := func(id, name, kind string) object { return object{"optionId": id, "name": name, "kind": kind} }
	switch {
	case a.Face == Claude:
		return []object{option("allow-once", "Yes", "allow_once"), option("allow-with-updates", "Yes, and don't ask again", "allow_always"),
			option("reject", "No", "reject_once")}
	case t.Server != "":
		return []object{option("allow_once", "Allow", "allow_once"), option("allow_session", "Allow for this session", "allow_always"),
			option("cancel", "Cancel", "reject_once")}
	}
	return []object{option("allow_once", "Yes, proceed", "allow_once"),
		option("allow_for_session", "Yes, and don't ask again for this command in this session", "allow_always"),
		option("cancel", "No, and tell Codex what to do differently", "reject_once")}
}

// form is the request that asks a question.
func (a *agent) form(id string, q Question) object {
	options := []object{}
	for _, o := range q.Options {
		options = append(options, object{"const": o, "title": o})
	}
	if a.Face == Claude {
		// With one question its text is the message of the form.
		field := object{"type": "string", "title": q.Header, "oneOf": options}
		if q.Multiple {
			field = object{"type": "array", "title": q.Header, "items": object{"anyOf": options}}
		}
		return object{"mode": "form", "toolCallId": id, "message": q.Text, "requestedSchema": object{"type": "object", "properties": object{
			"question_0": field, "question_0_custom": object{"type": "string", "title": "Other", "description": "Type your own answer (optional)."},
		}}}
	}
	fields := object{"choice": object{"type": "string", "title": q.Text, "description": q.Header}}
	if len(options) > 0 {
		fields["choice"].(object)["oneOf"] = append(options, object{"const": "None of the above", "title": "None of the above",
			"description": "Provide a different answer in the note field."})
		fields["choice_note"] = object{"type": "string", "title": "Additional answer or note"}
	}
	return object{"mode": "form", "toolCallId": id, "message": "Codex needs your input to continue.",
		"requestedSchema": object{"type": "object", "properties": fields, "required": []string{"choice"}}}
}

func (a *agent) counted(u Usage) object {
	out := object{"inputTokens": u.Input, "outputTokens": u.Output, "cachedReadTokens": u.CacheRead, "cachedWriteTokens": u.CacheWrite,
		"totalTokens": u.Input + u.Output + u.CacheRead + u.CacheWrite}
	if a.Face == Codex {
		out["thoughtTokens"] = 0
	}
	return out
}
