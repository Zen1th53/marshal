package engines

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session"
)

// toolServer is a tool server in this process. It answers what it was asked.
type toolServer struct {
	in, out *io.PipeReader
	to, say *io.PipeWriter
	stops   atomic.Int32
}

func (p *toolServer) Input() io.WriteCloser { return p.to }
func (p *toolServer) Output() io.ReadCloser { return p.out }
func (p *toolServer) Stop() error           { p.stops.Add(1); return errors.Join(p.to.Close(), p.say.Close()) }

func (p *toolServer) serve() {
	lines := bufio.NewScanner(p.in)
	for lines.Scan() {
		var m struct {
			ID     json.RawMessage
			Params struct {
				Name      string
				Arguments json.RawMessage
			}
		}
		if json.Unmarshal(lines.Bytes(), &m) != nil || m.ID == nil {
			continue
		}
		answer, _ := json.Marshal(object{"jsonrpc": "2.0", "id": m.ID, "result": object{
			"content": []object{{"type": "text", "text": m.Params.Name + " got " + strings.ReplaceAll(string(m.Params.Arguments), `"`, "")}}}})
		_, _ = p.say.Write(append(answer, '\n'))
	}
}

// playedHead is a head whose only engine is the played one, with a script of the node.
func playedHead(t *testing.T, name string) (h *Head, started *[]*toolServer) {
	t.Helper()
	home := t.TempDir()
	for _, one := range []string{"HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PATH"} {
		t.Setenv(one, home)
	}
	t.Setenv(playedVariable, filepath.Join(home, name))
	started = &[]*toolServer{}
	h = New()
	h.reach.faster = 1000
	h.reach.start = func(_ string, args []string, _ string, env []string) (session.Process, error) {
		if !slices.Equal(args, []string{"tools"}) || !slices.Contains(env, "PLACE=here") {
			return nil, errors.New("it was started in another way")
		}
		p := &toolServer{}
		p.in, p.to = io.Pipe()
		p.out, p.say = io.Pipe()
		go p.serve()
		*started = append(*started, p)
		return p, nil
	}
	h.Connect(Needs{AdapterFolder: t.TempDir()})
	t.Cleanup(h.Stop)
	return h, started
}

// told is a reply put together: its text, and everything else as lines.
type told struct {
	text, thought string
	steps, todo   []string
	asked         []Question
	contexts      []Context
	last          Event
}

// hear reads a reply to its end. Each question gets the choice with one of these labels.
func hear(t *testing.T, h *Head, s Session, message string, choices ...string) (r told) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for e := range h.Send(ctx, s, Message{Text: message, Context: true, Steps: true}) {
		r.last = e
		switch e.Kind {
		case KindText:
			r.text += e.Text
		case KindThinking:
			r.thought += e.Thinking.Text
		case KindActivity:
			r.steps = append(r.steps, string(e.Activity.State)+" "+e.Activity.Title)
			if e.Activity.Output+e.Activity.Why != "" {
				r.steps = append(r.steps, e.Activity.Output+"/"+e.Activity.Why)
			}
		case KindTodo:
			line := ""
			for _, one := range e.Todo {
				line += string(one.State) + " "
			}
			r.todo = append(r.todo, line)
		case KindContext:
			r.contexts = append(r.contexts, e.Context)
		case KindQuestion:
			r.asked = append(r.asked, e.Question)
			i := slices.IndexFunc(e.Question.Choices, func(c Choice) bool { return slices.Contains(choices, c.Label) })
			if i < 0 {
				t.Fatalf("nobody chooses here: %+v", e.Question)
			}
			if failed := h.Answer(s, e.Question.ID, e.Question.Choices[i].ID); failed != nil {
				t.Fatal(failed.Text)
			}
		}
	}
	return r
}

func has(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s: %q is not in\n%s", what, part, text)
		}
	}
}

// spoken is a message as a conversation sends its first one.
func spoken(text string) string {
	return "You do the work they ask for. Do not run it too long.\n\nThe user's message:\n\n" + text
}

// The played engine goes the way of the real ones, and a reply of each kind in the script
// "walk" comes over the ordinary stream.
func TestPlayedWalk(t *testing.T) {
	h, servers := playedHead(t, "walk.play")
	all := h.Engines()
	one := all[len(all)-1]
	if len(all) != 4 || one.Name != "played" || one.Title != "Played" || !one.Found || !one.Leads || one.Button != nil {
		t.Fatalf("%+v", all)
	}
	list, failed := h.ModelsOf(t.Context(), "played", "")
	if failed != nil || len(list.List) != 3 || list.Usual != "large" || list.List[0].UsualEffort != "high" || len(list.List[0].Efforts) != 4 || len(list.List[2].Efforts) != 0 {
		t.Fatalf("%+v %+v", list, failed)
	}
	folder := t.TempDir()
	tool := func(name string) ToolServer {
		return ToolServer{Name: name, Command: os.Args[0], Args: []string{"tools"}, Env: []string{"PLACE=here"}}
	}
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: folder, Model: "middle", Effort: "low",
		Tools:     []ToolServer{tool("marshal-memory"), tool("marshal-lookup")},
		ToolTitle: func(server, tool string, _ []byte) string { return "Title of " + server + " " + tool }}, nil)

	if failed != nil {
		t.Fatal(failed.Text)
	}
	modes := h.Modes(s)
	if len(modes.List) != 5 || modes.Now != "careful" || modes.List[1].Name != "Edit freely" || modes.List[1].About == "" {
		t.Errorf("%+v", modes)
	}

	r := hear(t, h, s, spoken("Hello"))
	has(t, "hello", r.text, "You said: Hello\n")
	if f := r.last.Finished; r.last.Kind != KindFinished || len(r.contexts) == 0 || f.Engine != "Played" || f.Model != "Played Middle" || f.TokensIn != 3600 || f.TokensOut != 60 || r.contexts[0].Size != 200000 || r.thought == "" {
		t.Errorf("%+v", r)
	}

	for choice, want := range map[string]string{"Yes — It needs a name in the settings": "Yes it is.", "No — The same words for everybody": "No it is.", "Skip this question": "Then I leave"} {
		r = hear(t, h, s, spoken("Please ask me."), choice)
		if has(t, "ask", r.text, want); len(r.asked) != 1 || !r.asked[0].Form || len(r.asked[0].Choices) != 3 || r.last.Kind != KindFinished {
			t.Errorf("%+v", r)
		}
	}

	settings := func() string {
		data, _ := os.ReadFile(filepath.Join(folder, "played", "settings.md"))
		return string(data)
	}
	r = hear(t, h, s, spoken("edit"), "No")
	has(t, "edit", r.text, "I left the settings")
	has(t, "settings", settings(), "Draft", "colour: grey")
	r = hear(t, h, s, spoken("edit"), "Yes")
	has(t, "edit", r.text, "The settings are changed")
	has(t, "settings", settings(), "Version", "dark blue")
	if len(r.asked) != 1 || r.asked[0].Form || !strings.HasPrefix(r.asked[0].Reason, "The page is hard to read") {
		t.Errorf("%+v", r)
	}
	has(t, "the question about the file", r.asked[0].Text, "Played wants to change played/settings.md:", "- - colour: grey", "+ - colour: dark blue")
	if strings.Count(r.asked[0].Text, "\n") < 25 {
		t.Errorf("a short change: %s", r.asked[0].Text)
	}

	r = hear(t, h, s, spoken("run"), "Yes")
	has(t, "run", strings.Join(r.steps, "\n"), "started Run make check", "done Run make check\nchecking the format ... ok\n", "failed Run make pictures\ndrawing 3 pictures\n", "/It ended with exit code 1.",
		"failed Look for the old pictures\n/There are no old pictures in this project")
	if len(r.asked) != 1 || r.asked[0].Reason == "" {
		t.Errorf("%+v", r.asked)
	}

	r = hear(t, h, s, spoken("todo"))
	same(t, r.todo, "started waiting waiting ", "done started waiting ", "done done started waiting ", "done done done done ")

	r = hear(t, h, s, spoken("remember"))
	has(t, "remember", strings.Join(r.steps, "\n"), "done Title of marshal-memory memory_remember")
	has(t, "remember", r.text, "The memory answered: memory_remember got {body:Every new page", "kind:decision")
	r = hear(t, h, s, spoken("lookup"))
	has(t, "lookup", r.text, "project_overview got {max_records:5}", "memory_recall got {question:")
	if len(r.asked) != 0 || len(*servers) != 2 {
		t.Errorf("%d servers, %+v", len(*servers), r.asked)
	}

	r = hear(t, h, s, spoken("fail"))
	if r.last.Kind != KindFailed || r.last.Failed.Text != "Played reports a problem: The connection to the model was lost." {
		t.Errorf("%+v", r.last)
	}
	r = hear(t, h, s, spoken("limit"))
	if l := r.last.Failed.Limit; !l.Reached || l.Model || time.Until(l.Resets) < 80*time.Second || time.Until(l.Resets) > 92*time.Second {
		t.Errorf("%+v", r.last)
	}
	if limits := h.Limits(t.Context()); len(limits) != 2 || limits[0].Used != 100 || limits[0].Window != 5*time.Hour || limits[1].Used != 63 {
		t.Errorf("%+v", limits)
	}

	// As a worker, a planner and a reviewer.
	r = hear(t, h, s, "You do one task in a project. Do not ask.\n\nThe task: A page about boats\nIt is done when: it is there\n\nWhat this project remembers: ask first")
	pages, _ := filepath.Glob(filepath.Join(folder, "played", "page-*.md"))
	if r.last.Kind != KindFinished || len(pages) != 1 {
		t.Fatalf("%+v, %q", r, pages)
	}
	page, _ := os.ReadFile(pages[0])
	has(t, "the page", string(page), "A page about boats\nIt is done when")
	has(t, "worker", hear(t, h, s, spoken("worker")).text, "I added the page")
	has(t, "plan", hear(t, h, s, "You plan work. Do not ask.").text, "Task: Write the first page\nDo: ")
	has(t, "review", hear(t, h, s, "You review the work of somebody else.\n\nThe task: ask").text, "Finding: medium | played | ")

	// Another mode asks for less.
	if now, failed := h.SetMode(t.Context(), s, "free"); failed != nil || now.Now != "free" {
		t.Errorf("%+v %+v", now, failed)
	}
	if r = hear(t, h, s, spoken("edit")); len(r.asked) != 0 || r.last.Kind != KindFinished {
		t.Errorf("%+v", r)
	}

	// A long reply is stopped.
	pieces := 0
	for e := range h.Send(t.Context(), s, Message{Text: spoken("long")}) {
		if e.Kind == KindText {
			if pieces++; pieces == 20 {
				h.Cancel(s)
			}
		}
		r.last = e
	}
	if f := r.last.Failed; !f.Stopped || pieces > 2000 || f.TokensIn != 6000 || f.TokensOut != 5200 {
		t.Errorf("%d pieces, %+v", pieces, r.last)
	}
	if failed := h.Close(s); failed != nil || (*servers)[0].stops.Load() == 0 || (*servers)[1].stops.Load() == 0 {
		t.Errorf("the tool servers were not ended: %+v", failed)
	}
}

// A refused limit lets its message through when its time has come, and a no without a word
// lets Marshal send the engine on. What is wrong in a script is said when it is opened.
func TestPlayedScript(t *testing.T) {
	h, _ := playedHead(t, "own.play")
	write := func(text string) {
		if err := os.WriteFile(os.Getenv(playedVariable), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, failed := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: t.TempDir()}, nil); failed == nil || !strings.Contains(failed.Text, "own.play: the file is not there") {
		t.Errorf("%+v", failed)
	}
	write("model: m | M\notherwise\n  dance\n")
	if _, failed := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: t.TempDir()}, nil); failed == nil || !strings.Contains(failed.Text, `own.play: line 3: "dance" is not a step`) {
		t.Errorf("%+v", failed)
	}
	write(`model: m | M
allowance: 5h limit | 42% | 5h | 2h
when: limit
  limit: 0s
  say: Free.
when it begins: This message is from Marshal
  say: On I go.
otherwise
  edit: ../outside.md
    | no
  call: nobody tool
  run: rm it
    asks
`)
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: t.TempDir()}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	r := hear(t, h, s, "limit")
	if !r.last.Failed.Limit.Reached {
		t.Errorf("%+v", r)
	}
	time.Sleep(time.Until(r.last.Failed.Limit.Resets) + 10*time.Millisecond)
	if r := hear(t, h, s, "limit"); r.text != "Free." {
		t.Errorf("%+v", r)
	}
	if limits := h.Limits(t.Context()); len(limits) != 1 || limits[0].Used != 42 {
		t.Errorf("after the limit: %+v", limits)
	}
	r = hear(t, h, s, "Go.", "No")
	has(t, "steps", strings.Join(r.steps, "\n"), "outside.md\n/The file cannot be read.", "failed nobody: tool\n/Marshal gave no tool server nobody to this session.", "failed Run rm it")
	if r.text != "\n\nOn I go." && r.text != "On I go." || r.last.Kind != KindFinished {
		t.Errorf("%+v", r)
	}
}

// The script "quiet" only says something, and a script of one's own under that name stays.
func TestPlayedQuiet(t *testing.T) {
	h, _ := playedHead(t, "quiet.play")
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: t.TempDir()}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if r := hear(t, h, s, spoken("ask")); r.text != "That is fine. There is nothing else to do." || len(r.asked)+len(r.steps) != 0 {
		t.Errorf("%+v", r)
	}
	if err := os.WriteFile(os.Getenv(playedVariable), []byte("model: m | M\notherwise\n  say: Mine.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, failed = h.OpenTelling(t.Context(), Order{Engine: "played", Folder: t.TempDir()}, nil); failed != nil {
		t.Fatal(failed.Text)
	}
	if r := hear(t, h, s, "Hello"); r.text != "Mine." {
		t.Errorf("%+v", r)
	}
}

// Without the variable nothing of the played engine is there.
func TestPlayedHidden(t *testing.T) {
	h, _ := playedHead(t, "walk.play")
	path := os.Getenv(playedVariable)
	t.Setenv(playedVariable, "")
	for _, e := range h.Engines() {
		if strings.Contains(strings.ToLower(e.Name+e.Title+e.Line), "played") {
			t.Errorf("%+v", e)
		}
	}
	for _, a := range h.Accounts() {
		if a.Engine == "played" {
			t.Errorf("%+v", a)
		}
	}
	_, opened := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: t.TempDir()}, nil)
	_, asked := h.ModelsOf(t.Context(), "played", "")
	for _, failed := range []*Failure{opened, asked} {
		if failed == nil || failed.Text != "Marshal does not know this engine." || failed.Button != nil {
			t.Errorf("%+v", failed)
		}
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the script was written")
	}
}
