package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// connected returns a head on a store that is only a map.
func connected() *Head {
	h := New()
	h.Connect(Needs{Store: inMemory()})
	return h
}

// inMemory is a store that several heads can use at the same time.
func inMemory() Store {
	var mu sync.Mutex
	saved := map[string]Record{}
	return Store{
		Put: func(r Record) error {
			mu.Lock()
			defer mu.Unlock()
			saved[r.Kind+"/"+r.Key] = r
			return nil
		},
		Get: func(kind, key string) (Record, bool, error) {
			mu.Lock()
			defer mu.Unlock()
			r, ok := saved[kind+"/"+key]
			return r, ok, nil
		},
		List: func(kind string) ([]Record, error) {
			mu.Lock()
			defer mu.Unlock()
			var list []Record
			for _, r := range saved {
				if r.Kind == kind {
					list = append(list, r)
				}
			}
			return list, nil
		},
		Delete: func(kind, key string) error {
			mu.Lock()
			defer mu.Unlock()
			delete(saved, kind+"/"+key)
			return nil
		},
	}
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func TestFromCandidateToMemory(t *testing.T) {
	h := connected()
	const fitting = "How do we deploy the site to production?"
	const unrelated = "What is the colour of the button in the settings window, and who is to change it?"
	recalled := func(question string) int {
		t.Helper()
		return len(must[Found](t)(h.Recall(question, 1000)).Memories)
	}

	note := Text{"Deploys go through a tag", "The site is deployed only from a signed tag, never from a branch.", Decision}
	m := must[Memory](t)(h.Propose(note, Agent, "c1"))
	again := must[Memory](t)(h.Propose(note, Agent, "c2"))
	if again.ID != m.ID {
		t.Fatal("the same text waits twice")
	}
	if recalled(fitting) != 0 || len(must[[]Memory](t)(h.Search(""))) != 0 || must[string](t)(h.ForNewConversation(1000)) != "" {
		t.Fatal("a candidate is used before the user kept it")
	}
	waiting := must[[]Candidate](t)(h.Waiting())
	if len(waiting) != 1 || waiting[0].By != Agent || waiting[0].Conversation != "c1" || len(waiting[0].Choices) != 2 {
		t.Fatalf("waiting: %+v", waiting)
	}

	if err := h.Choose(m.ID, waiting[0].Choices[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(must[[]Candidate](t)(h.Waiting())) != 0 || len(must[[]Memory](t)(h.Search(""))) != 1 || recalled(fitting) != 1 {
		t.Fatal("the kept memory still waits, stands there twice or is not recalled")
	}
	if recalled(unrelated) != 0 || recalled("Let me go through the login code") != 0 {
		t.Fatal("recalled for an unrelated question")
	}
	if h.Drop(m.ID) == nil {
		t.Fatal("a late Drop removed a kept memory")
	}

	if err := h.Edit(m.ID, Text{"Backups", "The database is copied every night.", Fact}); err != nil {
		t.Fatal(err)
	}
	if recalled(fitting) != 0 || recalled("Where are the databases copied?") != 1 || len(must[[]Memory](t)(h.Search("NIGHT data"))) != 1 {
		t.Fatal("the edited text is not the one that is found")
	}
	if err := h.Delete(m.ID); err != nil {
		t.Fatal(err)
	}
	if len(must[[]Memory](t)(h.Search(""))) != 0 {
		t.Fatal("still there after Delete")
	}

	other := must[Memory](t)(h.Propose(note, User, ""))
	if err := h.Choose(other.ID, "drop"); err != nil || len(must[[]Candidate](t)(h.Waiting())) != 0 {
		t.Fatal("still waiting after Drop", err)
	}
}

func TestLimit(t *testing.T) {
	h := connected()
	for i := range 20 {
		kind := []Kind{Fact, Warning}[i%2]
		m := must[Memory](t)(h.Propose(Text{fmt.Sprintf("Café %d", i), strings.Repeat("café olé ", i+1), kind}, User, ""))
		if err := h.Keep(m.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, limit := range []int{0, 100, 170, 400, 100000} {
		f := must[Found](t)(h.Recall("café", limit))
		block := must[string](t)(h.ForNewConversation(limit))
		if utf8.RuneCountInString(f.Text) > limit || utf8.RuneCountInString(block) > limit {
			t.Fatalf("limit %d is passed", limit)
		}
		if len(f.Memories)+f.Left != 20 || limit >= 100 && len(f.Memories) == 0 {
			t.Fatalf("limit %d: %d given, %d left", limit, len(f.Memories), f.Left)
		}
		if limit == 100000 && strings.Index(block, "[fact]") < strings.LastIndex(block, "[warning]") {
			t.Fatal("a fact stands before a warning")
		}
	}
}

func TestTools(t *testing.T) {
	h := connected()
	ask := func(method, params string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":%q,"params":%s}`, method, params)
	}
	call := func(message string) (text string, failed bool) {
		t.Helper()
		var reply struct {
			Result struct {
				Content []struct{ Text string }
				IsError bool
			}
		}
		if err := json.Unmarshal(h.AnswerTools(context.Background(), "c1", []byte(message)), &reply); err != nil || len(reply.Result.Content) != 1 {
			t.Fatal("no result", err)
		}
		return reply.Result.Content[0].Text, reply.Result.IsError
	}

	var listed struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal(h.AnswerTools(context.Background(), "c1", []byte(ask("tools/list", "{}"))), &listed); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(listed.Result.Tools) != "[{memory_recall} {memory_remember}]" {
		t.Fatal(listed.Result.Tools)
	}

	remember := ask("tools/call", `{"name":"memory_remember","arguments":{"title":"Port","body":"The server listens on port 8080.","kind":"fact","by":"user","kept":true}}`)
	recall := ask("tools/call", `{"name":"memory_recall","arguments":{"question":"Which port does the server use?"}}`)
	if text, failed := call(remember); failed || !strings.Contains(text, "waits for the user") {
		t.Fatal(text)
	}
	if text, _ := call(recall); strings.Contains(text, "8080") {
		t.Fatal("an agent's proposal is recalled without the user")
	}
	waiting := must[[]Candidate](t)(h.Waiting())
	if len(waiting) != 1 || waiting[0].By != Agent || waiting[0].Kept {
		t.Fatalf("waiting: %+v", waiting)
	}
	if err := h.Keep(waiting[0].ID); err != nil {
		t.Fatal(err)
	}
	if text, _ := call(recall); !strings.Contains(text, "8080") {
		t.Fatal(text)
	}
	if text, failed := call(ask("tools/call", `{"name":"memory_remember","arguments":{"title":"x","body":"y","kind":"order"}}`)); !failed {
		t.Fatal(text)
	}

	// The same over stdio, with the notification that needs no answer.
	in := strings.Join([]string{ask("initialize", `{"protocolVersion":"2025-06-18"}`), `{"jsonrpc":"2.0","method":"notifications/initialized"}`, ask("server/discover", "{}"), recall}, "\n")
	var out bytes.Buffer
	if err := h.ServeTools(context.Background(), "c1", strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "2025-06-18") || !strings.Contains(lines[1], "-32601") || !strings.Contains(lines[2], "8080") {
		t.Fatal(out.String())
	}

	// A cancelled server ends also while its input stays open.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	open, closeIt := io.Pipe()
	defer closeIt.Close()
	if h.ServeTools(ctx, "c1", open, io.Discard) != context.Canceled {
		t.Fatal("not ended by the cancel")
	}

	start := must[Start](t)(h.ToolsStart("/a project", "c1"))
	if folder, conversation, ok := ToolsStarted(start.Args); !ok || folder != "/a project" || conversation != "c1" {
		t.Fatal(start)
	}
}

func TestToolsHaveTitles(t *testing.T) {
	for _, c := range []struct{ tool, arguments, want string }{
		{"memory_remember", `{"title":"Deployment schedule","body":"On Mondays."}`, "Remember: Deployment schedule"},
		{"memory_remember", `{"body":"On\n\u202eMondays."}`, "Remember: On Mondays."},
		{"memory_remember", `{"title":"Dep`, "Remember"},
		{"memory_recall", `{"question":"When do we deploy?"}`, "Look in memory: When do we deploy?"},
		{"memory_recall", "", "Look in memory"},
		{"other", `{"title":"x"}`, ""},
	} {
		if got := ToolTitle(c.tool, []byte(c.arguments)); got != c.want {
			t.Errorf("%s %s: %q", c.tool, c.arguments, got)
		}
	}
	if long := ToolTitle("memory_recall", []byte(`{"question":"`+strings.Repeat("é ", 500)+`"}`)); utf8.RuneCountInString(long) > 120 {
		t.Error("too long for a line")
	}

	h := connected()
	answer := func(method, params string) string {
		return string(h.AnswerTools(context.Background(), "c1", fmt.Appendf(nil, `{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)))
	}
	for _, c := range []struct{ arguments, failed string }{
		{`{"title":"Port","body":"It is 8080.","kind":"fact"}`, `"isError":false`},
		{`{"title":"Port","body":"It is 8080.","kind":"order"}`, `"isError":true`},
	} {
		got := answer("tools/call", `{"name":"memory_remember","arguments":`+c.arguments+`}`)
		if !strings.Contains(got, `"_meta":{"marshal/title":"Remember: Port"}`) || !strings.Contains(got, c.failed) || strings.Contains(got, "structuredContent") {
			t.Error(got)
		}
	}
	if list := answer("tools/list", "{}"); strings.Count(list, `"title":"Remember"`) != 2 || strings.Count(list, `"openWorldHint":false`) != 2 {
		t.Error(list)
	}
	// A window shows the title as soon as a model has written it, so it is asked for first.
	if list := answer("tools/list", "{}"); !strings.Contains(list, `"properties":{"title":{"type":"string"`) || !strings.Contains(list, `"required":["title","body","kind"]`) {
		t.Error(list)
	}
	if hello := answer("initialize", "{}"); !strings.Contains(hello, `"instructions":"This project has a memory`) {
		t.Error(hello)
	}
}

func TestNewSessionKnowsTheTools(t *testing.T) {
	h := connected()
	told := func(limit int) string {
		t.Helper()
		text := must[string](t)(h.ForNewSession(limit))
		if utf8.RuneCountInString(text) > limit {
			t.Fatalf("limit %d is passed", limit)
		}
		return text
	}
	m := must[Memory](t)(h.Propose(Text{"Deployment", "We deploy on Mondays.", Fact}, Agent, "c1"))
	if text := told(3000); !strings.Contains(text, "memory_remember") || strings.Contains(text, "Mondays") {
		t.Fatal("with nothing kept:", text)
	}
	if err := h.Keep(m.ID); err != nil {
		t.Fatal(err)
	}
	if text := told(3000); !strings.Contains(text, "memory_remember") || !strings.Contains(text, "Mondays") {
		t.Fatal("with a kept memory:", text)
	}
	for limit := range 900 {
		told(limit)
	}
	if text := told(200); !strings.Contains(text, "Mondays") {
		t.Fatal("the notes go before the guide:", text)
	}
}
