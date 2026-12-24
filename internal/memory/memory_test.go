package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf8"
)

// connected returns a head on a store that is only a map.
func connected() *Head {
	saved := map[string]Record{}
	h := New()
	h.Connect(Needs{Store: Store{
		Put: func(r Record) error { saved[r.Kind+"/"+r.Key] = r; return nil },
		Get: func(kind, key string) (Record, bool, error) {
			r, ok := saved[kind+"/"+key]
			return r, ok, nil
		},
		List: func(kind string) ([]Record, error) {
			var list []Record
			for _, r := range saved {
				if r.Kind == kind {
					list = append(list, r)
				}
			}
			return list, nil
		},
		Delete: func(kind, key string) error { delete(saved, kind+"/"+key); return nil },
	}})
	return h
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
	if len(must[[]Candidate](t)(h.Waiting())) != 0 || recalled(fitting) != 1 {
		t.Fatal("the kept memory is not recalled")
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
