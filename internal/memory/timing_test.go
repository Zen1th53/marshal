package memory

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/remember"
)

// soon is the longest that anything of this branch may hold something back.
const soon = 250 * time.Millisecond

func TestDropBetweenPolls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connected()
		waiting, changed := h.WaitingChanged(t.Context()), h.Changed(t.Context())
		m := must[Memory](t)(h.Propose(Text{"Ships", "On Mondays.", Fact}, Agent, ""))
		if len(must[[]Candidate](t)(h.Waiting())) != 1 {
			t.Fatal("the window did not see the proposal")
		}
		if err := h.ChooseSeen(m.ID, drop, m.Changed); err != nil {
			t.Fatal(err)
		}
		timeout := time.After(soon)
		for _, signal := range []<-chan struct{}{waiting, changed} {
			select {
			case <-signal:
			case <-timeout:
				t.Fatal("the window was not told to remove the proposal")
			}
		}
	})
}

// A reply stands still while its engine waits for a tool. So each answer must come at
// once and by itself, while the engine keeps its side open and has not asked more.
func TestToolsAnswerAtOnce(t *testing.T) {
	h := connected()
	kept(t, h, "Port", "The server listens on port 8080.")
	in, ask := io.Pipe()
	answers, out := io.Pipe()
	ended := make(chan error, 1)
	go func() { ended <- h.ServeTools(context.Background(), "c1", in, out) }()
	lines := make(chan string, 100)
	go func() {
		all := bufio.NewScanner(answers)
		all.Buffer(nil, 1<<20)
		for all.Scan() {
			lines <- all.Text()
		}
	}()
	next := func(id int, want string) {
		t.Helper()
		asked := time.Now()
		select {
		case line := <-lines:
			var one struct{ ID int }
			if err := json.Unmarshal([]byte(line), &one); err != nil || one.ID != id || !strings.Contains(line, want) {
				t.Fatalf("answer %d: %v in %s", id, err, line)
			}
			if took := time.Since(asked); took > soon {
				t.Fatalf("answer %d took %v", id, took)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("answer %d was held", id)
		}
	}
	message := func(id int, method, params string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`+"\n", id, method, params)
	}
	recall := `{"name":"memory_recall","arguments":{"question":"Which port?"}}`
	for i, m := range []struct{ method, params, want string }{
		{"initialize", "{}", "marshal-memory"},
		{"tools/list", "{}", "memory_remember"},
		{"tools/call", recall, "8080"},
		{"tools/call", `{"name":"memory_remember","arguments":{"title":"Ships","body":"On Mondays.","kind":"fact"}}`, "Proposed"},
	} {
		if _, err := io.WriteString(ask, message(i, m.method, m.params)); err != nil {
			t.Fatal(err)
		}
		next(i, m.want)
	}
	// Several at once are still answered one by one.
	var burst strings.Builder
	for id := 10; id < 30; id++ {
		burst.WriteString(message(id, "tools/call", recall))
	}
	if _, err := io.WriteString(ask, burst.String()); err != nil {
		t.Fatal(err)
	}
	for id := 10; id < 30; id++ {
		next(id, "8080")
	}
	ask.Close()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
}

// The tools of an engine are another process: only the store is common. The clock of
// this test is not the real one, so a slow computer cannot make it fail.
func TestAProposalIsHeardAtOnce(t *testing.T) {
	for _, c := range []struct {
		name  string
		watch func(*Head, context.Context) <-chan struct{}
	}{{"WaitingChanged", (*Head).WaitingChanged}, {"Changed", (*Head).Changed}} {
		for pause := 10 * time.Millisecond; pause < 2*time.Second; pause += 330 * time.Millisecond {
			synctest.Test(t, func(t *testing.T) {
				store := Needs{Store: inMemory()}
				window, engine := New(), New()
				window.Connect(store)
				engine.Connect(store)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				changed := c.watch(window, ctx)
				heard := func(what string, do func()) {
					t.Helper()
					time.Sleep(pause)
					did := time.Now()
					do()
					<-changed
					if took := time.Since(did); took > soon {
						t.Fatalf("%s: %s was heard after %v", c.name, what, took)
					}
				}
				heard("a proposal of an engine", func() {
					asked(t, engine, "tools/call", `{"name":"memory_remember","arguments":{"title":"Ships","body":"On Mondays.","kind":"fact"}}`)
				})
				heard("a click in the other window", func() {
					if err := window.ChooseSeen(must[[]Candidate](t)(window.Waiting())[0].ID, "keep", time.Time{}); err != nil {
						t.Fatal(err)
					}
				})
				time.Sleep(3 * time.Second)
				select {
				case <-changed:
					t.Fatal("a signal without a change")
				default:
				}
			})
		}
	}
}

// All this stands between Send and the first word of an engine.
func TestWhatAnEngineIsToldIsReadyAtOnce(t *testing.T) {
	h := connected()
	for i := range 300 {
		m := remember.Memory{ID: fmt.Sprint("m", i), Title: fmt.Sprint("Rule ", i), Body: strings.Repeat("Prices are kept in cents. ", 40), Kind: "fact", Kept: true}
		data, err := json.Marshal(m)
		if err == nil { // straight into the store: Propose compares each with all others
			err = h.needs.Store.Put(Record{Kind: "memory", Key: m.ID, Bytes: data})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	needs := h.needs
	needs.Conversations = func(most int) ([]Talk, error) {
		var all []Talk
		for i := range most {
			talk := Talk{ID: fmt.Sprint("t", i), Title: "Prices", Last: time.Now()}
			for range 200 {
				talk.Turns = append(talk.Turns, TalkTurn{Engine: "claude", Asked: "What does it cost?", Answered: strings.Repeat("It costs three. ", 200)})
			}
			all = append(all, talk)
		}
		return all, nil
	}
	h.Connect(needs)
	for what, tell := range map[string]func() (string, error){
		"the notes":              func() (string, error) { return h.ForNewSession(3000) },
		"the notes for a second": func() (string, error) { return h.ForSecond(3000) },
		"the last conversations": func() (string, error) { return h.LastConversations("c1", "codex", 4000) },
		"what is new":            func() (string, error) { text, _, err := h.Since(Told{}, "c1", 3000); return text, err },
		"what fits a task":       func() (string, error) { f, err := h.Recall("the prices in cents", 3000); return f.Text, err },
	} {
		began := time.Now()
		if text := must[string](t)(tell()); text == "" {
			t.Error("nothing is told of", what)
		}
		if took := time.Since(began); took > soon {
			t.Errorf("%s took %v", what, took)
		}
	}
}

// Each needless call of a tool costs the user a round with the model before the first
// word, so an engine is told exactly when there is nothing to look up.
func TestNoNeedlessLook(t *testing.T) {
	h := connected()
	answer := func(method, params string) string {
		t.Helper()
		return asked(t, h, method, params)
	}
	recall := func(arguments string) string {
		return answer("tools/call", `{"name":"memory_recall","arguments":`+arguments+`}`)
	}
	told := func() string { return must[string](t)(h.ForNewSession(3000)) }
	const nothing, all, more = "Nothing is kept so far", "All notes that are kept so far stand here", "More notes are kept than fit here"
	only := func(text, want string) {
		t.Helper()
		for _, one := range []string{nothing, all, more} {
			if strings.Contains(text, one) != (one == want) {
				t.Errorf("%q: %v in: %s", one, one != want, text)
			}
		}
	}

	only(told(), nothing)
	if got := recall(`{}`); !strings.Contains(got, nothing) || !strings.Contains(got, `"isError":false`) {
		t.Error(got)
	}
	kept(t, h, "Tea", "It costs 350 cents.")
	only(told(), all)
	// An engine that has not looked at the arguments may call the question a query, or leave it out.
	for _, arguments := range []string{`{"query":"tea price"}`, `{}`} {
		if got := recall(arguments); !strings.Contains(got, "350") || !strings.Contains(got, `"isError":false`) {
			t.Error(arguments, got)
		}
	}
	if got := ToolTitle("memory_recall", []byte(`{"query":"tea price"}`)); got != "Look in memory: tea price" {
		t.Error(got)
	}

	// While one cannot be read, it is not known whether these are all.
	if err := h.needs.Store.Put(Record{Kind: "memory", Key: "bad", Bytes: []byte("{")}); err != nil {
		t.Fatal(err)
	}
	text, err := h.ForNewSession(3000)
	if err == nil {
		t.Error("a damaged memory is not told")
	}
	only(text, "")
	if err := h.needs.Store.Delete("memory", "bad"); err != nil {
		t.Fatal(err)
	}

	for i := range 20 {
		kept(t, h, fmt.Sprint("Rule ", i), strings.Repeat("Prices are kept in cents. ", 10))
	}
	only(told(), more)
	if f := must[Found](t)(h.Recall("prices in cents", 1000)); !strings.Contains(f.Text, more) {
		t.Error("a task is not told that more fit:", f.Text)
	}
	for _, said := range []string{answer("initialize", "{}"), answer("tools/list", "{}"), told()} {
		if strings.Contains(said, "before you start") || !strings.Contains(said, "routine step") {
			t.Error(said)
		}
	}
}
