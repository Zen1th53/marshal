package session

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/engines/session/antigravity"
	"github.com/Zen1th53/marshal/internal/engines/session/mask"
	"github.com/Zen1th53/marshal/internal/engines/session/output"
)

// toolUpdate is a tool call or a change to one. Fields left out keep what was
// said before.
type toolUpdate struct {
	ID      string          `json:"toolCallId"`
	Name    string          `json:"name"`
	Title   string          `json:"title"`
	Kind    string          `json:"kind"`
	Status  string          `json:"status"`
	Input   json.RawMessage `json:"rawInput"`
	Output  json.RawMessage `json:"rawOutput"`
	Content []change        `json:"content"`
	Places  []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Meta json.RawMessage `json:"_meta"`
}

// change is one part of what a call shows: the change of a file, or a text.
type change struct {
	Type string          `json:"type"`
	Path string          `json:"path"`
	Old  string          `json:"oldText"`
	New  string          `json:"newText"`
	Text json.RawMessage `json:"content"`
}

func (c change) text() string {
	var in struct {
		Text string `json:"text"`
	}
	if c.Type == "content" {
		_ = json.Unmarshal(c.Text, &in)
	}
	return in.Text
}

// tool is what the engine has said about one call.
type tool struct {
	id, name, title, kind string
	input                 map[string]any
	changes               []change
	places                []string
	bare                  func(string) string // nil, or kind.command

	shown, ended bool
	refused      bool      // the user said no to it
	denied       bool      // its mode did, see Session.denied
	taken        bool      // and the session may have no tool for it at all
	asked        bool      // the engine asked before it
	approval     bool      // and said that it is for a tool of a server
	began, runs  time.Time // when it was told, and when it got its yes
	label        string    // as it was shown
	known        bool      // the label tells what the call does
	said         bool      // and will not say more
	of           string    // the call of the helper that uses it
	helper       bool      // it is such a call
	private      bool      // it is about a file that the engine keeps for itself
	out          output.Output
	news         time.Time // when the engine said something about it last
	waits        bool      // it is held back until its title says more, see Session.named
}

// used takes in a report about a call, and shows its beginning and its end once.
func (s *Session) used(t *turn, u toolUpdate, begins bool) *tool {
	final := u.Status == "completed" || u.Status == "failed"
	one := t.tools[u.ID]
	if one == nil {
		one = &tool{id: u.ID, bare: s.kind.command}
		t.tools[u.ID] = one
		if final && !begins {
			one.shown, one.ended = true, true // the end of a call that nobody saw
		}
	}
	name, of := s.kind.call(u.Meta)
	if name != "" {
		u.Name = name
	}
	if s.kind.step != nil {
		u.Title = s.kind.step(u.Title)
	}
	one.of, one.news = first(of, one.of), time.Now()
	var texts []string
	for _, c := range u.Content {
		// Before the end a text is what the call is about, such as the work of a helper.
		if text := c.text(); final && text != "" {
			texts = append(texts, text)
		}
	}
	one.out.Take(texts, u.Output, u.Meta)
	one.name, one.title, one.kind = first(u.Name, one.name), first(u.Title, one.title), first(u.Kind, one.kind)
	var input map[string]any
	if json.Unmarshal(u.Input, &input) == nil && len(input) > 0 {
		one.input = input
	}
	if changes := slices.DeleteFunc(slices.Clone(u.Content), func(c change) bool { return c.Type != "diff" || c.Path == "" }); len(changes) > 0 {
		one.changes = changes
	}
	if len(u.Places) > 0 {
		one.places = nil
		for _, place := range u.Places {
			if place.Path != "" && !slices.Contains(one.places, place.Path) {
				one.places = append(one.places, place.Path)
			}
		}
	}
	one.helper = slices.Contains(s.kind.helpers, one.name) || one.name == "" && slices.Contains(s.kind.helpers, one.title)
	if !one.shown && !slices.Contains(t.held, one) {
		s.release(t)
		s.thought(t, false, "")
		t.refused = false // the engine goes on
		t.held = append(t.held, one)
		if s.kind.late {
			s.showSoon(t, one) // some calls never say more
		}
	}
	if final || !s.kind.late || one.says() && s.named(one) {
		s.showTo(t, one)
	}
	if one.shown && !one.ended && !one.said && one.says() {
		// It had to be shown before the engine said all of what it does.
		known := one.known
		one.known, one.said = true, s.whole(one)
		if label := s.words(one); label != one.label {
			one.label = label
			if !known {
				one.began = time.Now() // until now it was only being written
			}
			t.tell(one.activity(Started))
			if !known {
				s.watch(t, one)
			}
		}
	}
	if final && !one.ended {
		one.ended = true
		state := Done
		if u.Status == "failed" {
			state, one.denied, one.taken = Broken, s.denied(one), s.order.Advises
		}
		t.apart = true
		t.tell(one.end(state))
		if state == Done {
			t.planned(s.kind, one)
			s.strays(t, one)
		}
		s.await(t)
	}
	return one
}

// show puts the held calls on the stream as they are known now. It comes before the
// words and the questions of the engine, so the order stays.
func (s *Session) show(t *turn) {
	held := t.held
	t.held = nil
	s.tellOf(t, held)
}

// showTo shows one call. Others stay held: several are on their way at once, and what one
// of them does says nothing about the rest.
func (s *Session) showTo(t *turn, one *tool) {
	if i := slices.Index(t.held, one); i >= 0 {
		t.held = slices.Delete(t.held, i, i+1)
		s.tellOf(t, []*tool{one})
	}
}

func (s *Session) tellOf(t *turn, held []*tool) {
	for _, one := range held {
		if one.began.IsZero() {
			one.began = time.Now()
		}
		one.shown, one.known, one.label = true, one.says(), s.words(one)
		one.said = one.known && s.whole(one)
		t.order, t.apart = append(t.order, one), true
		t.tell(one.activity(Started))
		s.watch(t, one)
	}
}

// Server tools can have arbitrary arguments and results. Codex also
// labels some exec_command calls as reads or searches.
func (o *tool) runsCommand() bool {
	if o.approval || o.input["server"] != nil || o.input["serverName"] != nil ||
		o.name == antigravity.ToolCall || strings.HasPrefix(o.name, "mcp__") {
		return false
	}
	switch o.name {
	case "exec_command", "Bash", "PowerShell", "run_command":
		return true
	}
	return o.kind == "execute" || o.kind == "" && o.name == "" && o.rawCommand() != ""
}

func (o *tool) activity(state string) Event {
	e := Event{Kind: Activity, ID: o.id, Text: o.label, State: state, Helper: o.helper, Of: o.of}
	if o.runsCommand() {
		e.Command = o.rawCommand()
		if state != Started {
			e.Code = o.out.Code()
		}
	}
	return e
}

// end is the last event of a call: with what a command printed, and with why it
// failed, as far as the engine tells.
func (o *tool) end(state string) Event {
	e := o.activity(state)
	e.Took = o.took()
	printed, cut := o.out.Text()
	printed = mask.Secrets(printed)
	runs := o.command() != "" || o.kind == "execute" && o.name != antigravity.ToolCall
	if runs {
		e.Printed, e.Cut = printed, cut
	}
	e.Declined = state == Broken && (o.refused || o.denied)
	if state == Broken && !o.refused {
		if !runs { // what it printed is not shown, and says more than a code
			e.Why = plain(strings.NewReplacer("<tool_use_error>", "", "</tool_use_error>", "").Replace(printed), 300)
		}
		e.Why = first(e.Why, o.out.Why())
		if o.denied && (o.taken || e.Why == "") {
			e.Printed, e.Cut, e.Why = "", false, onlyReads
		}
	}
	if state == Done && !o.refused {
		e.Change = o.changed()
	}
	return e
}

// took is how long an ended call ran, without the time in which it waited for its
// yes. It is 0 where nobody knows: the call was refused, or its beginning and its end
// were told at once.
func (o *tool) took() time.Duration {
	from := o.began
	if o.asked {
		from = o.runs
	}
	if took := time.Since(from); !from.IsZero() && !o.refused && took >= time.Millisecond {
		return took
	}
	return 0
}

// How each engine names a tool of one of the servers that Marshal gave it. Marshal
// says yes to those by itself, so a title, which a model can write, does not count.

func claudeTool(server string, o *tool) bool {
	return server != "" && strings.HasPrefix(o.name, claudePrefix(server))
}

func claudePrefix(server string) string {
	return "mcp__" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, server) + "__"
}

func codexName(server string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return '_'
		}
		return r
	}, server)
}

func codexTool(server string, o *tool) bool {
	name := codexName(server)
	// The first when the call was told before the request, the second when not.
	return o.approval && name != "" && (o.input["server"] == name || o.input["serverName"] == name)
}

func antigravityTool(server string, o *tool) bool {
	of, _, _ := antigravity.Used(o.input)
	return server != "" && o.name == antigravity.ToolCall && of == server
}

// says reports whether the input tells what the call does. Claude Code reports a
// call when the model begins to write it; the input comes field by field.
func (o *tool) says() bool {
	switch o.kind {
	case "execute":
		return o.command() != ""
	case "edit", "read":
		return o.path() != ""
	}
	return len(o.input) > 0
}

func (o *tool) text(names ...string) string {
	for _, name := range names {
		if text, ok := o.input[name].(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

func (o *tool) path() string { return o.text("file_path", "path", "Path", "notebook_path") }

// command is what a call runs, or "" when the engine does not tell.
func (o *tool) command() string {
	if o.bare != nil {
		if line := o.commandLine(); line != "" {
			return o.bare(line)
		}
	}
	return o.rawCommand()
}

func (o *tool) commandLine() string {
	return o.text("command", "cmd", "CommandLine", "command_line")
}

func (o *tool) rawCommand() string {
	if line := o.commandLine(); line != "" {
		return line
	}
	for _, name := range []string{"command", "cmd"} {
		if list, ok := o.input[name].([]any); ok {
			var words []string
			for _, word := range list {
				words = append(words, fmt.Sprint(word))
			}
			return strings.Join(words, " ")
		}
	}
	return ""
}

// files are the files that a call changes or reads, as seen from the folder.
func (o *tool) files(folder string) (names []string) {
	paths := slices.Clone(o.places)
	for _, c := range o.changes {
		paths = append(paths, c.Path)
	}
	if path := o.path(); path != "" {
		paths = append(paths, path)
	}
	for _, path := range paths {
		if near, err := filepath.Rel(folder, path); err == nil && filepath.IsLocal(near) {
			path = near
		}
		if !slices.Contains(names, path) {
			names = append(names, path)
		}
	}
	return names
}

// tidy is the name of a tool of a server in the form that people read.
func tidy(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if server, tool, ok := strings.Cut(rest, "__"); ok {
			return server + ": " + tool
		}
	}
	return name
}

// words is the short title of a call: what it does and with what.
func (o *tool) words(folder string, easy func(tool, title string) string) string {
	const limit = 160
	files := strings.Join(o.files(folder), ", ")
	_, team := o.input["receiverThreadIds"] // Codex: for or about its helpers
	switch {
	case team && o.text("prompt") != "":
		return oneLine("Give a helper work: "+plain(o.text("prompt"), limit), limit)
	case team && o.title == "wait":
		return "Wait for the helpers"
	case team:
		return "Look after the helpers"
	case o.name == antigravity.ToolCall:
		server, tool, _ := antigravity.Used(o.input)
		return oneLine(first(server, "A tool server")+": "+first(tool, "a tool"), limit)
	case o.command() != "":
		return "Run " + first(plain(mask.Secrets(o.command()), limit), "a command")
	case o.kind == "edit" && files != "":
		return oneLine("Change "+files, limit)
	case o.kind == "delete" && files != "":
		return oneLine("Delete "+files, limit)
	case o.kind == "move" && files != "":
		return oneLine("Move "+files, limit)
	case o.kind == "read" && files != "":
		return oneLine("Read "+files, limit)
	case o.kind == "search" && o.text("pattern", "query") != "":
		return oneLine("Search for "+o.text("pattern", "query"), limit)
	case o.kind == "fetch" && o.text("url", "query") != "":
		return oneLine("Look at "+o.text("url", "query"), limit)
	}
	name, title := plain(tidy(o.name), 80), plain(tidy(o.title), limit)
	if title == "" {
		title = plain(o.text("description"), limit)
	}
	if easy != nil {
		title = easy(o.name, title)
	}
	return first(title, name, "Use a tool")
}

// request says what the user is asked to allow: the whole command, or every
// change of the files. title is Marshal's own name for the tool, or "".
func (o *tool) request(engine, folder, title string, easy func(tool, title string) string) string {
	files := strings.Join(o.files(folder), ", ")
	changes := o.edits()
	switch {
	case o.command() != "":
		return engine + " wants to run this command:\n" + visible(o.command())
	case o.name == antigravity.ToolCall:
		server, tool, given := antigravity.Used(o.input)
		text := engine + " wants to use " + first(plain(tool, 120), "a tool") + " of " + first(plain(server, 120), "a tool server")
		if title != "" {
			text = engine + " wants to use \"" + title + "\""
		}
		return withDetails(text, given)
	case o.kind == "execute" && o.input["server"] == nil && !strings.HasPrefix(o.name, "mcp__"):
		// The words can leave out a part of what runs, so they are named as such.
		return engine + " wants to run a command. It describes it as: " + first(visible(o.title), "no description")
	case len(changes) > 0:
		return engine + " wants to change " + oneLine(files, 400) + ":\n" + linesOf(changes)
	case files != "":
		verb := map[string]string{"edit": "change ", "delete": "delete ", "move": "move ", "read": "read "}[o.kind]
		return engine + " wants to " + first(verb, "use ") + oneLine(files, 400) + "."
	}
	text := engine + " wants to use " + first(plain(tidy(o.name), 120), plain(tidy(o.title), 160), "a tool")
	input := o.input
	if easy != nil && o.name != "" && !strings.HasPrefix(o.name, "mcp__") {
		text = engine + " wants to do this: " + o.words(folder, easy)
	}
	if given, ok := input["arguments"].(map[string]any); ok { // of a server's tool
		text, input = engine+" wants to use "+first(plain(o.title, 160), "a tool"), given
	}
	if title != "" {
		text = engine + " wants to use \"" + title + "\""
	}
	return withDetails(text, input)
}

// withDetails adds what a tool gets, one line for each.
func withDetails(text string, input map[string]any) string {
	var details []string
	for name, value := range input {
		switch value.(type) {
		case string, bool, float64:
			if shown := plain(fmt.Sprint(value), 300); shown != "" {
				details = append(details, oneLine(spaced(name), 40)+": "+shown)
				continue
			}
		}
		details = append(details, oneLine(spaced(name), 40)+": more than fits here")
	}
	slices.Sort(details)
	if len(details) == 0 {
		return text + "."
	}
	return text + ":\n" + strings.Join(details, "\n")
}

// edits are the changes that a call shows, or else those that its input says.
func (o *tool) edits() []change {
	if len(o.changes) == 0 && o.path() != "" {
		c := change{Path: o.path(), Old: o.text("old_string", "Target"), New: o.text("new_string", "content", "Replacement", "Content")}
		if c.Old+c.New != "" {
			return []change{c}
		}
	}
	return o.changes
}

// linesOf shows changes line by line, each under the path of its file when there are several.
func linesOf(changes []change) string {
	var parts []string
	for _, c := range changes {
		if len(changes) > 1 {
			parts = append(parts, oneLine(c.Path, 300))
		}
		parts = append(parts, c.lines())
	}
	return strings.Join(parts, "\n")
}

// changed is what a call that has ended changed in files. It is kept with the conversation,
// so keys are hidden and a very long one is cut.
func (o *tool) changed() string {
	const most = 64 << 10
	if o.private || o.kind != "edit" && o.kind != "delete" && o.kind != "move" {
		return ""
	}
	text := mask.Secrets(linesOf(o.edits()))
	if len(text) <= most {
		return text
	}
	text = strings.ToValidUTF8(text[:most], "")
	if i := strings.LastIndexByte(text, '\n'); i > 0 {
		text = text[:i]
	}
	return text + "\n… and more than fits here"
}

// reason is why the engine asks, in its own words and on one line, or "". The adapters
// of Claude Code and Codex tell it only to a client that names itself the one of
// JetBrains, which Marshal does not. What is there without that is what the model says
// that a command does.
func (o *tool) reason(told string) string {
	if o.command() != "" {
		told = first(told, o.text("description", "command_description", "toolSummary"))
	}
	return plain(mask.Secrets(strings.TrimPrefix(told, "Reason: ")), 600)
}

// safeText preserves line breaks and tabs across streamed pieces.
func safeText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' {
			return r
		}
		if r < ' ' || r == 0x7f || r >= 0x80 && r < 0xa0 || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return '·'
		}
		return r
	}, text)
}

func visible(text string) string {
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	return strings.ReplaceAll(safeText(text), "\t", " ")
}

// lines shows a change with "-" before the old lines and "+" before the new.
func (c change) lines() string {
	const around, most = 2, 200
	split := func(text string) []string {
		if text == "" {
			return nil
		}
		return strings.Split(visible(text), "\n")
	}
	old, now := split(c.Old), split(c.New)
	head := 0
	for head < min(len(old), len(now)) && old[head] == now[head] {
		head++
	}
	tail := 0
	for tail < min(len(old), len(now))-head && old[len(old)-1-tail] == now[len(now)-1-tail] {
		tail++
	}
	var out []string
	add := func(sign string, lines []string) {
		for _, line := range lines {
			out = append(out, sign+line)
		}
	}
	add("  ", old[max(0, head-around):head])
	add("- ", old[head:len(old)-tail])
	add("+ ", now[head:len(now)-tail])
	add("  ", old[len(old)-tail:len(old)-tail+min(tail, around)])
	if len(out) > most {
		out = append(out[:most], fmt.Sprintf("… and %d more lines", len(out)-most))
	}
	return strings.Join(out, "\n")
}

// ActiveHelpers counts distinct helpers with an open call in this reply.
// A background launch can return before the helper's own calls arrive.
func (s *Session) ActiveHelpers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turn == nil {
		return 0
	}
	active := make(map[string]bool)
	for _, call := range s.turn.tools {
		if call.ended {
			continue
		}
		if call.helper && call.id != "" {
			active[call.id] = true
		}
		if call.of != "" {
			active[call.of] = true
		}
	}
	return len(active)
}
