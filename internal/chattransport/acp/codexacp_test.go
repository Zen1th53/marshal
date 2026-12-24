package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
	"github.com/Zen1th53/marshal/internal/usage"
)

// codexTalk is a conversation with the stand-in for Codex's adapter.
type codexTalk struct {
	chattransport.SessionDriver
	t       *testing.T
	agent   *acptest.Runner
	seen    []chattransport.Observation
	session chattransport.Session
}

func codexScenario(t *testing.T, name string) acptest.Scenario {
	t.Helper()
	s, err := acptest.Named(name)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func codexTalks(t *testing.T, o CodexOptions, scenarios ...acptest.Scenario) *codexTalk {
	t.Helper()
	if o.Mode == "" {
		o.Mode = CodexWorkspaceWrite
	}
	c := &codexTalk{t: t, agent: &acptest.Runner{Face: acptest.Codex, Scenarios: scenarios},
		session: chattransport.Session{Binary: "/bin/node", Args: []string{"index.js"}, Dir: t.TempDir(), Env: []string{"INITIAL_AGENT_MODE=" + o.Mode}}}
	d, err := NewCodex(o, chattransport.DriverOptions{Runner: c.agent})
	if err != nil {
		t.Fatal(err)
	}
	c.SessionDriver = d
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func codexIn(t *testing.T, name string) *codexTalk {
	t.Helper()
	return codexTalks(t, CodexOptions{}, codexScenario(t, name))
}

func (c *codexTalk) start() *codexTalk {
	c.t.Helper()
	if err := c.Start(timeout(c.t, patience), c.session); err != nil {
		c.t.Fatal(err)
	}
	return c
}

func (c *codexTalk) say(id string) {
	c.t.Helper()
	if err := c.Send(timeout(c.t, patience), chattransport.Turn{ID: id, Text: "go"}, chattransport.Delivery{}); err != nil {
		c.t.Fatal(err)
	}
}

func (c *codexTalk) until(what string, fits func(chattransport.Observation) bool) chattransport.Observation {
	c.t.Helper()
	limit := time.After(patience)
	for {
		select {
		case o, ok := <-c.Events():
			if !ok {
				c.t.Fatalf("the stream ended before %s", what)
			}
			if c.seen = append(c.seen, o); fits(o) {
				return o
			}
		case <-limit:
			c.t.Fatalf("no %s", what)
		}
	}
}

func codexKind(k chattransport.EventKind) func(chattransport.Observation) bool {
	return func(o chattransport.Observation) bool { return o.Event != nil && o.Event.Kind == k }
}

func (c *codexTalk) result() *chattransport.Event {
	c.t.Helper()
	return c.until("the end of the turn", codexKind(chattransport.EventResult)).Event
}

func (c *codexTalk) asks() chattransport.Observation {
	c.t.Helper()
	return c.until("a request", func(o chattransport.Observation) bool { return o.Ask != nil })
}

func (c *codexTalk) said() string {
	var out []string
	for _, o := range c.seen {
		if codexKind(chattransport.EventText)(o) {
			out = append(out, o.Event.Text)
		}
	}
	return strings.Join(out, "|")
}

// wrote is what the stand-in wrote down.
func (c *codexTalk) wrote(kind string) string {
	var out []string
	for _, e := range c.agent.Journal() {
		if e.Kind == kind {
			out = append(out, string(e.Data))
		}
	}
	return strings.Join(out, "\n")
}

func (c *codexTalk) asked(method string) string {
	out := ""
	for _, p := range c.agent.Params(method) {
		out += string(p) + "\n"
	}
	return out
}

// A session is handed over only in the owner's mode, which is chosen in it too.
func TestCodexOwnerApproves(t *testing.T) {
	if _, err := NewCodex(CodexOptions{Mode: "agent"}, chattransport.DriverOptions{}); !errors.Is(err, ErrNotOwnersMode) {
		t.Errorf("a model as the reviewer: %v", err)
	}
	for _, mode := range codexOwnersModes {
		c := codexTalks(t, CodexOptions{Mode: mode}, codexScenario(t, "settings")).start()
		c.say("1")
		c.result()
		if !strings.Contains(c.said(), "mode="+mode) || !strings.Contains(c.asked("session/set_config_option"), `"`+mode+`"`) {
			t.Errorf("%s: %s; chosen %s", mode, c.said(), c.asked("session/set_config_option"))
		}
	}

	// The variable had no effect: a model would have been the reviewer.
	c := codexIn(t, "mode-stuck")
	c.session.Env = nil
	if err := c.Start(timeout(t, patience), c.session); !errors.Is(err, ErrNotOwnersMode) || !errors.Is(err, chattransport.ErrRefused) {
		t.Errorf("a session in the mode agent: %v", err)
	}
	if end := c.wrote("end"); end == "" {
		t.Error("the refused adapter still runs")
	}

	// It opened in the owner's mode and does not take the choice of it.
	refuses := acptest.Scenario{}
	if err := json.Unmarshal([]byte(`{"on":{"session/set_config_option":{"error":{"code":-32602,"message":"not allowed"}}}}`), &refuses); err != nil {
		t.Fatal(err)
	}
	c = codexTalks(t, CodexOptions{}, refuses)
	if err := c.Start(timeout(t, patience), c.session); !errors.Is(err, ErrNotOwnersMode) || c.wrote("end") == "" {
		t.Errorf("a refused choice: %v; ended %q", err, c.wrote("end"))
	}

	c = codexIn(t, "mode-other-after-resume-codex").start()
	id := c.until("the session", codexKind(chattransport.EventSession)).Event.SessionID
	if err := c.Resume(timeout(t, patience), chattransport.SessionRef{ID: id}); !errors.Is(err, ErrNotOwnersMode) {
		t.Errorf("a continued session in the mode agent: %v", err)
	}
	if err := c.Send(timeout(t, patience), chattransport.Turn{ID: "1", Text: "go"}, chattransport.Delivery{}); err == nil {
		t.Error("a message went to a session that is not the owner's")
	}
	if n := strings.Count(c.wrote("turn"), "\n"); c.wrote("turn") != "" {
		t.Errorf("%d turns ran", n+1)
	}
}

// Neither the owner by a slip nor the agent by itself leaves the owner's modes.
func TestCodexKeepsTheOwnersModes(t *testing.T) {
	leaves := acptest.Scenario{}
	if err := json.Unmarshal([]byte(`{"turns":[{"steps":[{"say":"I change."},{"mode":"agent-full-access"},{"hold":true}]}]}`), &leaves); err != nil {
		t.Fatal(err)
	}
	c := codexTalks(t, CodexOptions{}, leaves).start()
	facts := c.until("the modes", func(o chattransport.Observation) bool { return o.Facts != nil && len(o.Facts.Mode.List) > 0 }).Facts
	var offered []string
	for _, m := range facts.Mode.List {
		offered = append(offered, m.ID)
	}
	if !slices.Equal(offered, codexOwnersModes) {
		t.Errorf("offered: %q", offered)
	}
	for _, mode := range []string{"agent", "agent-full-access"} {
		err := chattransport.Configure(timeout(t, patience), c.SessionDriver, chattransport.Choice{Option: chattransport.OptionMode, Value: mode})
		if !errors.Is(err, chattransport.ErrNotOffered) || strings.Contains(c.asked("session/set_config_option"), `"`+mode+`"`) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	if err := chattransport.Configure(timeout(t, patience), c.SessionDriver, chattransport.Choice{Option: chattransport.OptionMode, Value: CodexReadOnly}); err != nil {
		t.Error(err)
	}
	c.say("1")
	warned := c.until("the warning", func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Note == chattransport.NoteWarning
	})
	if !strings.Contains(warned.Event.Text, "agent-full-access") {
		t.Errorf("warned: %q", warned.Event.Text)
	}
	if end := c.until("the end of the process", codexKind(chattransport.EventExit)); end.Turn != "1" {
		t.Errorf("the turn that was cut off: %+v", end)
	}
}

// One request for each thing that needs a word; the answer "always" is never given.
func TestCodexPermissions(t *testing.T) {
	c := codexIn(t, "permission").start()
	for i, yes := range []bool{true, false} {
		c.say(string(rune('1' + i)))
		o := c.asks()
		if o.Ask.ToolName == codexServerTool || len(o.Questions) > 0 {
			t.Errorf("asked: %+v", o.Ask)
		}
		if err := c.Decide(timeout(t, patience), *o.Ask, chattransport.Decision{Allow: yes}); err != nil {
			t.Fatal(err)
		}
		// A no ends the turn as a stop does, not as a failure.
		if end := c.result(); end.IsError == yes || !yes && end.Text != "interrupted" {
			t.Errorf("answer %v: the turn ended with %+v", yes, end)
		}
	}
	// The adapter has no No with which Codex goes on, so the owner reads why the
	// turn is over, once and only after the No.
	var why []string
	for _, o := range c.seen {
		if o.Event != nil && o.Event.Note == chattransport.NoteWarning {
			why = append(why, string(o.Turn)+": "+o.Event.Text)
		}
	}
	if len(why) != 1 || !strings.HasPrefix(why[0], "2: You refused this. Codex stopped there") {
		t.Errorf("the owner reads %q", why)
	}
	ran := strings.Split(c.wrote("tool"), "\n")
	if len(ran) != 2 || !strings.Contains(ran[0], `"ran":true`) || !strings.Contains(ran[1], `"ran":false`) {
		t.Errorf("ran: %q", ran)
	}
	if answers := c.wrote("tool") + c.wrote("answer"); strings.Contains(answers, "allow_for_session") {
		t.Errorf("a permission for longer: %s", answers)
	}

	// Without a request there is none to show: such a call has run already.
	c = codexIn(t, "unasked-tool").start()
	c.say("1")
	c.result()
	if slices.ContainsFunc(c.seen, func(o chattransport.Observation) bool { return o.Ask != nil }) || !strings.Contains(c.wrote("tool"), `"ran":true`) {
		t.Errorf("an unasked call: %s", c.wrote("tool"))
	}
}

// The server's tool has its whole name, and only the adapter's own mark makes one.
func TestCodexServerTools(t *testing.T) {
	server := MCPServer{Name: "marshal", Command: "/bin/marshal", Args: []string{"mcp"}}
	c := codexTalks(t, CodexOptions{MCPServers: []MCPServer{server}, Instructions: "Be brief."}, codexScenario(t, "own-tool")).start()
	c.say("1")
	o := c.asks()
	if o.Ask.ToolName != CodexToolName("marshal", "project_status") || !strings.Contains(string(o.Ask.Input), "project_status") {
		t.Errorf("asked: %+v", o.Ask)
	}
	if err := c.Decide(timeout(t, patience), *o.Ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	c.result()
	var session string
	for _, o := range c.seen {
		if codexKind(chattransport.EventSession)(o) {
			session = o.Event.SessionID
		}
	}
	if err := c.Resume(timeout(t, patience), chattransport.SessionRef{ID: session}); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"session/new", "session/resume"} {
		if got := c.asked(method); !strings.Contains(got, `"marshal"`) || !strings.Contains(got, "/bin/marshal") || !strings.Contains(got, "Be brief.") {
			t.Errorf("%s: %s", method, got)
		}
	}

	for name, call := range map[string]struct{ meta, input, want string }{
		"no mark":      {`{}`, `{"server":"marshal","tool":"project_status"}`, ""},
		"no server":    {`{"is_mcp_tool_call":true}`, `{"serverName":"marshal"}`, codexServerTool},
		"another tool": {`{"is_mcp_tool_call":true}`, `{"server":"other","tool":"x","arguments":{"server":"marshal"}}`, "other: x"},
	} {
		got := codexToolKind(json.RawMessage(call.meta))
		if got == codexServerTool {
			got = codexNamed(json.RawMessage(call.input))
		}
		if got != call.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestCodexQuestions(t *testing.T) {
	c := codexIn(t, "question").start()
	c.say("1")
	o := c.asks()
	if len(o.Questions) != 1 || o.Questions[0].Text != "Which database?" || o.Questions[0].Header != "Database" || o.Ask.Summary != "Which database?" {
		t.Fatalf("asked: %+v, %+v", o.Questions, o.Ask)
	}
	answer := func(o chattransport.Observation, values ...string) string {
		t.Helper()
		if err := chattransport.AnswerQuestions(timeout(t, patience), c.SessionDriver, *o.Ask, []chattransport.Answer{{Question: o.Questions[0].ID, Values: values}}); err != nil {
			t.Fatal(err)
		}
		c.result()
		return c.said()
	}
	if said := answer(o, "Postgres"); !strings.Contains(said, `"choice":"Postgres"`) {
		t.Errorf("one choice: %s", said)
	}
	c.say("2")
	if said := answer(c.asks(), "my own words"); !strings.Contains(said, `"choice_note":"my own words"`) {
		t.Errorf("own words: %s", said)
	}

	// A form of a tool server keeps the places the protocol gives.
	q := []chattransport.Question{{ID: "a", Header: "Title", Text: "Described"}}
	ask := chattransport.PermissionAsk{Input: json.RawMessage(`{"message":"The server wants to know","requestedSchema":{"properties":{"a":{"title":"Title","description":"Described"}}}}`)}
	if got, _ := codexQuestions(q, ask); got[0].Header != "Title" || got[0].Text != "Described" {
		t.Errorf("another form: %+v", got)
	}
	ask.Input = json.RawMessage(`{"message":"` + codexInputMessage + `","requestedSchema":{"properties":{"a":{"title":"The password?","_meta":{"codex":{"isSecret":true}}}}}}`)
	if got, _ := codexQuestions(q, ask); !got[0].Secret || got[0].Header != "" || got[0].Text != "The password?" || q[0].Secret {
		t.Errorf("a secret: %+v", got)
	}
}

func codexQuota(c *codexTalk) usage.Quota {
	c.t.Helper()
	q, err := c.Limits(timeout(c.t, patience))
	if err != nil {
		c.t.Fatal(err)
	}
	return q
}

func TestCodexLimits(t *testing.T) {
	c := codexIn(t, "quota-rises").start()
	// The first report is asked for without waiting for it.
	eventually(t, "no limits", func() bool { return codexQuota(c).Known })
	if q := codexQuota(c); !q.Known || q.Provider != "codex" || len(q.Windows) != 2 || q.Windows[0].LeftPercent != 60 || q.Windows[0].LimitID != "" || q.Windows[0].ResetsAt.IsZero() {
		t.Errorf("before: %+v", q)
	}
	c.say("1")
	c.result()
	if q := codexQuota(c); q.Windows[0].LeftPercent != 19 || q.Windows[1].LeftPercent != 88 {
		t.Errorf("after: %+v", q)
	}
	for name, wait := range map[string]time.Duration{"limit-reached": 45 * time.Second, "limit-of-the-week": 50 * time.Hour, "limit-without-time": 0} {
		c := codexIn(t, name).start()
		c.say("1")
		end := c.until("the end of the turn", codexKind(chattransport.EventResult))
		if !end.Event.IsError {
			t.Errorf("%s: %+v", name, end.Event)
		}
		// What the host waits for is a spent window with its time.
		var until time.Time
		for _, w := range codexQuota(c).Windows {
			if w.LeftPercent <= 0 {
				until = w.ResetsAt
			}
		}
		if wait == 0 {
			if !until.IsZero() {
				t.Errorf("%s: an invented time %s", name, until)
			}
		} else if left := time.Until(until); left < wait-15*time.Second || left > wait+time.Second {
			t.Errorf("%s: it waits %s", name, left)
		}
	}
	none := codexIn(t, "no-quota").start()
	if q, err := none.Limits(timeout(t, patience)); err == nil && q.Known {
		t.Errorf("no report: %+v", q)
	}

	for pool, want := range map[string]usage.Window{
		"codex":           {Label: "5h"},
		"codex_bengalfox": {Label: "GPT-5.3-Codex-Spark · 5h", LimitID: usage.CodexLimitID("codex_bengalfox")},
		"limit:credits":   {Label: "Other Codex limit · 5h", LimitID: usage.CodexLimitID("credits")},
	} {
		if got, ok := codexLimit(pool, "", usage.Window{Label: "5h"}); !ok || got != want {
			t.Errorf("%s: %+v", pool, got)
		}
	}
	if _, ok := codexLimit("credits", "", usage.Window{}); ok {
		t.Error("credits are not a limit with a period")
	}
}

func TestCodexContinuesAndCopies(t *testing.T) {
	for name, method := range map[string]string{"plain": "session/resume", "only-load": "session/load"} {
		c := codexTalks(t, CodexOptions{Instructions: "Be brief.", Folders: []string{"/more"}}, codexScenario(t, name)).start()
		first := c.until("the session", codexKind(chattransport.EventSession)).Event.SessionID
		c.say("1")
		c.result()
		c.seen = nil
		if err := c.Resume(timeout(t, patience), chattransport.SessionRef{ID: first}); err != nil {
			t.Fatal(name, err)
		}
		c.say("2")
		c.result()
		if strings.Count(c.said(), "|") > 0 {
			t.Errorf("%s: shown again: %s", name, c.said())
		}
		if got := c.asked(method); !strings.Contains(got, "Be brief.") || !strings.Contains(got, `"/more"`) {
			t.Errorf("%s: %s", method, got)
		}
		copied, err := c.Fork(timeout(t, patience), chattransport.SessionRef{ID: first})
		if err != nil || copied.ID == "" || copied.ID == first {
			t.Errorf("%s: a copy %+v, %v", name, copied, err)
		}
	}
	c := codexIn(t, "no-continuing").start()
	if can := c.Capabilities(); can.Fork || can.Resume {
		t.Errorf("offered: %+v", can)
	}
	c = codexIn(t, "session-gone").start()
	if err := c.Resume(timeout(t, patience), chattransport.SessionRef{ID: "lost"}); err == nil || !strings.Contains(err.Error(), "Session not found") {
		t.Errorf("a lost session: %v", err)
	}
}

func TestCodexAddsAndStops(t *testing.T) {
	add := func(c *codexTalk) error {
		return c.Send(timeout(t, patience), chattransport.Turn{ID: "2", Text: "be quick"}, chattransport.Delivery{Steer: "1"})
	}
	working := func(name string) *codexTalk {
		c := codexIn(t, name).start()
		c.say("1")
		c.until("a text", codexKind(chattransport.EventTextDelta))
		return c
	}
	c := working("long-turn")
	if err := add(c); err != nil {
		t.Fatal(err)
	}
	c.result()
	if !strings.Contains(c.said(), "You added: be quick") {
		t.Errorf("said: %s", c.said())
	}
	late := working("steer-too-late")
	if err := add(late); err == nil {
		t.Error("an addition that came too late counts as arrived")
	}
	if n := len(late.agent.Params("session/prompt")); n != 1 || strings.Count(late.wrote("turn"), "\n") != 0 {
		t.Errorf("%d messages; turns: %s", n, late.wrote("turn"))
	}
	stopped := working("long-turn")
	if err := stopped.Interrupt(timeout(t, patience), "1"); err != nil {
		t.Fatal(err)
	}
	if end := stopped.result(); end.Text != "interrupted" {
		t.Errorf("stopped: %+v", end)
	}
	deaf := working("deaf-to-stop")
	began := time.Now()
	_ = deaf.Interrupt(timeout(t, patience), "1")
	if err := deaf.Close(); err != nil || time.Since(began) > patience {
		t.Errorf("a deaf agent: %v after %s", err, time.Since(began))
	}
}

// Whatever a crash cuts off, the message counts as sent and is not sent again.
func TestCodexCrash(t *testing.T) {
	for _, name := range []string{"crash-before-text", "crash-in-text", "crash-before-end", "crash-while-asking"} {
		c := codexIn(t, name).start()
		c.say("1") // no refusal
		end := c.until("the end of the process", codexKind(chattransport.EventExit))
		if end.Turn != "1" || !end.Event.IsError || len(c.agent.Params("session/prompt")) != 1 {
			t.Errorf("%s: %+v, %d messages", name, end.Event, len(c.agent.Params("session/prompt")))
		}
	}
}

func TestCodexSignIn(t *testing.T) {
	c := codexIn(t, "signed-out")
	if err := c.Start(timeout(t, patience), c.session); !errors.Is(err, ErrSignIn) || errors.Is(err, ErrNotOwnersMode) || !strings.Contains(err.Error(), "codex login") {
		t.Errorf("signed out: %v", err)
	}
	c = codexIn(t, "signed-in-after")
	if err := c.Start(timeout(t, patience), c.session); !errors.Is(err, ErrSignIn) {
		t.Errorf("the first try: %v", err)
	}
	c.start()
	c.until("the account", func(o chattransport.Observation) bool {
		return o.Facts != nil && strings.EqualFold(o.Facts.Plan, "plus") && o.Facts.Account != "" && o.Facts.Account != "owner@example.com"
	})
	c = codexIn(t, "sign-in-lost").start()
	c.say("1")
	c.result()
	c.say("2")
	if end := c.result(); !strings.Contains(end.Text, ErrSignIn.Error()) {
		t.Errorf("lost: %+v", end)
	}
}

// A conversation shows one list of commands.
func TestCodexCommands(t *testing.T) {
	c := codexIn(t, "plain").start()
	c.say("1")
	c.result()
	n := 0
	for _, o := range c.seen {
		if o.Facts != nil {
			n = max(n, len(o.Facts.Commands))
		}
	}
	if n != 2 {
		t.Errorf("%d commands", n)
	}
}

// Requests as the real adapter sends them: a file change has no input and says
// only "Edit files", and a command stands inside a shell's.
func TestCodexRequestsOfTheRealAdapter(t *testing.T) {
	const update, request = `{"send":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"{session}","update":%s}}}`,
		`{"send":{"jsonrpc":"2.0","id":%q,"method":"session/request_permission","params":{"sessionId":"{session}","toolCall":%s,"options":[{"optionId":"allow_once","name":"Yes, proceed","kind":"allow_once"},{"optionId":"allow_for_session","name":"Yes, and don't ask again","kind":"allow_always"},{"optionId":"cancel","name":"No","kind":"reject_once"}]}}}`
	steps := strings.Join([]string{
		fmt.Sprintf(update, `{"sessionUpdate":"tool_call","toolCallId":"call6","kind":"edit","title":"Editing files","status":"in_progress","content":[{"type":"diff","oldText":null,"newText":"x\n","path":"/project/c.txt"}],"locations":[{"path":"/project/c.txt"}]}`),
		fmt.Sprintf(request, "r1", `{"toolCallId":"call6","title":"Edit files","locations":[{"path":"/project/c.txt"}],"kind":"edit","status":"pending"}`),
		fmt.Sprintf(request, "r2", `{"toolCallId":"call7","title":"make","rawInput":{"command":"/bin/bash -lc 'make'","cwd":"/project"},"kind":"execute","status":"pending"}`),
		fmt.Sprintf(update, `{"sessionUpdate":"tool_call_update","toolCallId":"call7","_meta":{"terminal_output_delta":{"data":"cc a.c\n","terminal_id":"call7"}}}`),
		`{"send":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"{session}","update":{"sessionUpdate":"session_info_update","_meta":{"codex":{"error":{"message":"overloaded","willRetry":true}}}}}}}`,
		`{"send":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"{session}","update":{"sessionUpdate":"session_info_update","_meta":{"codex":{"error":{"message":"overloaded","willRetry":true}}}}}}}`,
		fmt.Sprintf(update, `{"sessionUpdate":"tool_call_update","toolCallId":"call7","status":"failed","_meta":{"terminal_output_delta":{"data":"no a.c\n","terminal_id":"call7"},"terminal_exit":{"exit_code":2,"signal":null,"terminal_id":"call7"}}}`),
		`{"say":"done"}`}, ",")
	var s acptest.Scenario
	if err := json.Unmarshal([]byte(`{"turns":[{"steps":[`+steps+`]}]}`), &s); err != nil {
		t.Fatal(err)
	}
	c := codexTalks(t, CodexOptions{}, s).start()
	c.say("1")
	used := c.until("the call", codexKind(chattransport.EventToolUse)).Event
	if used.ToolInput != "Editing files: /project/c.txt" {
		t.Errorf("the call is shown as %q", used.ToolInput)
	}
	ask := c.asks().Ask
	if ask.ToolName != "edit" || ask.Summary != "Edit files: /project/c.txt" || !strings.Contains(string(ask.Input), "/project/c.txt") {
		t.Errorf("a file change: %+v, %s", ask, ask.Input)
	}
	if err := c.Decide(timeout(t, patience), *ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ask.Input), `"newText":"x\n"`) {
		t.Errorf("the request does not say what changes: %s", ask.Input)
	}
	ask = c.asks().Ask
	if ask.ToolName != "execute" || !strings.Contains(ask.Summary, "make") {
		t.Errorf("a command: %+v", ask)
	}
	if err := c.Decide(timeout(t, patience), *ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	c.result()
	var printed []string
	again := 0
	for _, o := range c.seen {
		if codexKind(chattransport.EventToolResult)(o) {
			printed = append(printed, o.Event.Output)
		}
		if o.Event != nil && o.Event.Note == chattransport.NoteRetry {
			again++
		}
	}
	if len(printed) != 1 || printed[0] != "cc a.c\nno a.c\n\n(exit code 2)" {
		t.Errorf("the command printed %q", printed)
	}
	if again != 1 {
		t.Errorf("it says %d times that Codex tries again", again)
	}
}

// The start and the end of a command as codex-acp 2.17.0 writes them when Codex
// takes it for listing files: a description, no command, and the exit code apart
// from the output. A part of what ran is missing in the description.
func TestCodexCommandWithoutItsWords(t *testing.T) {
	const update = `{"send":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"{session}","update":%s}}}`
	steps := strings.Join([]string{
		fmt.Sprintf(update, `{"sessionUpdate":"tool_call","toolCallId":"exec-1","name":"exec_command","kind":"read","title":"List files in 'nonexistent-dir-xyz'","status":"in_progress"}`),
		fmt.Sprintf(update, `{"sessionUpdate":"tool_call_update","toolCallId":"exec-1","status":"failed","content":[{"type":"content","content":{"type":"text","text":"ALPHA-LINE\nls: cannot access\n"}}],"rawOutput":{"exit_code":2}}`),
		`{"say":"ok"}`}, ",")
	var s acptest.Scenario
	if err := json.Unmarshal([]byte(`{"turns":[{"steps":[`+steps+`]}]}`), &s); err != nil {
		t.Fatal(err)
	}
	c := codexTalks(t, CodexOptions{}, s).start()
	c.say("1")
	used := c.until("the call", codexKind(chattransport.EventToolUse)).Event
	const want = "Codex's description: List files in 'nonexistent-dir-xyz'"
	if used.ToolInput != want || used.Detail != want || used.Quiet != chattransport.QuietRead {
		t.Errorf("the call is shown as %q, %q, %q", used.ToolInput, used.Detail, used.Quiet)
	}
	ended := c.until("its end", codexKind(chattransport.EventToolResult)).Event
	if !ended.IsError || !strings.Contains(ended.Output, "ALPHA-LINE") || !strings.HasSuffix(ended.Output, "(exit code 2)") {
		t.Errorf("its end: %+v", ended)
	}
}

// A stop of the owner is no refusal.
func TestCodexStopIsNoRefusal(t *testing.T) {
	c := codexIn(t, "long-turn").start()
	c.say("1")
	c.until("a text", codexKind(chattransport.EventTextDelta))
	if err := c.Interrupt(timeout(t, patience), "1"); err != nil {
		t.Fatal(err)
	}
	if end := c.result(); end.Text != "interrupted" {
		t.Errorf("the turn ended with %+v", end)
	}
	for _, o := range c.seen {
		if o.Event != nil && o.Event.Note == chattransport.NoteWarning {
			t.Errorf("the owner reads %q", o.Event.Text)
		}
	}
}
