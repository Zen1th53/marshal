package marshal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
)

// playedHere opens Marshal with all branches real. script is the played engine's; without
// one it is not asked for. No program can start.
func playedHere(t *testing.T, script string) (*root, *page) {
	t.Helper()
	return playedIn(t, script, t.TempDir(), t.TempDir())
}

func playedIn(t *testing.T, script, folder, state string) (*root, *page) {
	t.Helper()
	alone(t)
	t.Setenv("MARSHAL_PLAYED_ENGINE", script)
	head := engines.New()
	head.StartWith(func(program string, _ []string, _ string, _ []string) (engines.Process, error) {
		return nil, errors.New("nothing may start here: " + program)
	})
	r := beginWith(t, head, folder, state)
	return r, visit(t, r)
}

// With its variable the whole program works with the played engine: it is offered with its
// models and modes, asks, takes the answer, and works in the terminal window too.
func TestPlayedEngineIsOffered(t *testing.T) {
	r, p := playedHere(t, filepath.Join(t.TempDir(), "walk.play"))
	defer r.close()
	f := p.until("the played engine", func(f frame) bool {
		return f.Marshal.Provider == "played" && f.Conversation.Facts.Model.Current == "large" && len(f.Conversation.Facts.Mode.Options) == 5
	})
	p.say(f, "Please ask me")
	f = p.until("its question", asks)
	p.decide(f, "Yes", "")
	f = p.until("the reply", ended(1))
	if !strings.Contains(said(f), "greets everybody by name") {
		t.Fatalf("not what the script says: %+v", f.Thread)
	}
	if all, _, err := r.needsOfTerminal(nil).Engines(t.Context()); err != nil || len(all) != 1 || all[0].Name != "Played" {
		t.Fatalf("not in the terminal window: %+v %v", all, err)
	}
}

// Without the variable nothing shows that there is such an engine.
func TestPlayedEngineIsHidden(t *testing.T) {
	r, p := playedHere(t, "")
	defer r.close()
	f := p.until("the page", func(f frame) bool { return f.Conversation.ID != "" })
	if strings.Contains(strings.ToLower(f.raw), `"played`) {
		t.Fatalf("on the page: %s", f.raw)
	}
	for _, e := range r.engines.Engines() {
		if e.Name == "played" {
			t.Fatal("among the engines")
		}
	}
	for _, a := range r.engines.Accounts() {
		if a.Engine == "played" {
			t.Fatal("among the accounts")
		}
	}
	all, _, _ := r.needsOfTerminal(nil).Engines(t.Context())
	for _, e := range all {
		if e.ID == "played" || e.Name == "Played" {
			t.Fatalf("in the terminal window: %+v", e)
		}
	}
}

// Two models of the played engine answer side by side through real ACP sessions. With a
// script without a permission mode that only reads, no second can be added.
func TestPlayedEngineAnswersTwice(t *testing.T) {
	plain, err := os.ReadFile("../engines/played/walk.play")
	if err != nil {
		t.Fatal(err)
	}
	at := strings.Index(string(plain), "mode: look")
	_, after, _ := strings.Cut(string(plain[at:]), "\n")
	for _, c := range []struct {
		script string
		reads  bool
	}{{string(plain[:at]) + after, false}, {string(plain), true}} {
		script := filepath.Join(t.TempDir(), "two.play")
		if err := os.WriteFile(script, []byte(c.script), 0o600); err != nil {
			t.Fatal(err)
		}
		func() {
			r, p := playedHere(t, script)
			defer r.close()
			f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
			if !c.reads {
				// The page learns what an engine can be a moment after its models.
				f = p.shows("why it cannot be the second", rawHas("has no mode here in which it only reads"))
				if got := p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "second", "value": "add"}); got["status"] != "refused" {
					t.Fatalf("not refused: %v", got)
				}
				all, _, err := r.needsOfTerminal(nil).Engines(t.Context())
				if err != nil || len(all) != 1 || !all[0].NotSecond || !strings.Contains(all[0].AsSecond, "has no mode here in which it only reads") {
					t.Fatalf("the terminal does not say why: %+v %v", all, err)
				}
				return
			}
			p.press(f, map[string]any{"action": "second", "value": "add"})
			f = p.until("the second", func(f frame) bool {
				s := drawn(f).Conversation.Facts.Second
				return s != nil && s.Model.Current == "middle"
			})
			p.say(f, "Hello there")
			_, turn := p.both("both ends", 1)
			if turn.State != "complete" || turn.text() == "" || turn.Second == nil || turn.Second.State != "complete" || turn.Second.text() == "" {
				t.Fatalf("not both: %+v %+v", turn, turn.Second)
			}
		}()
	}
}
