package engines

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every engine is listed, with how it stands with it and what one click does.
func TestEveryEngineIsListed(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	folder := t.TempDir() // only Codex and Claude Code are there, and nothing starts them
	for _, name := range []string{"codex", "claude"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", folder)
	lines := func() string {
		var all []string
		for _, e := range h.Engines() {
			line := e.Name + ": " + e.Line
			if e.Button != nil {
				line += " [" + e.Button.Label + "]"
				if e.Button.Page == "" {
					t.Error("a button without a page")
				}
			}
			all = append(all, line)
		}
		return strings.Join(all, "\n")
	}
	const claude, none = "claude: Installed. Its first use shows whether it is signed in.\n", "\nantigravity: Not installed on this computer. [Install Antigravity]"
	if got := lines(); got != claude+"codex: Installed. Its first use shows whether it is signed in."+none {
		t.Error(got)
	}
	h.signed(key{engine: "codex"}, true, nil)
	if got := lines(); got != claude+"codex: Installed and signed in."+none {
		t.Error(got)
	}
	h.signed(key{engine: "codex"}, false, nil)
	if got := lines(); got != claude+"codex: Installed, but not signed in. [How to sign in to Codex]"+none {
		t.Error(got)
	}
}

// The variables of an order count before the user's own, and change neither the account
// nor the settings of the adapter.
func TestEnv(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	second := twoAccounts(t)
	t.Setenv("GOCACHE", "/home/cache")
	order := Order{Engine: "codex", Account: of(h, "codex")[1].ID, Folder: t.TempDir(),
		Env: []string{"GOCACHE=/work/cache", "npm_config_cache=/work/npm", "CODEX_HOME=/elsewhere", "CODEX_CONFIG={}"}}
	if _, failed := h.OpenTelling(context.Background(), order, nil); failed != nil {
		t.Fatal(failed.Text)
	}
	got := map[string]string{} // a program gets the last one of a name
	for _, entry := range f.env {
		name, value, _ := strings.Cut(entry, "=")
		got[name] = value
	}
	if _, settings := got["CODEX_CONFIG"]; settings || got["GOCACHE"] != "/work/cache" || got["npm_config_cache"] != "/work/npm" || got["CODEX_HOME"] != second {
		t.Errorf("%q", f.env)
	}
	order.Env = []string{"GOCACHE"}
	if _, failed := h.OpenTelling(context.Background(), order, nil); failed == nil {
		t.Error("a variable without a value was taken")
	}
}

// The reason of a request comes beside the question, which stays as it is.
func TestReason(t *testing.T) {
	air := func(o object, why string) object {
		o["_meta"] = object{"jetbrains": object{"air": object{"version": 1, "permission": object{"version": 1, "title": "Run command?", "description": why}}}}
		return o
	}
	command := func(input object) object {
		return call(object{"toolCallId": "a", "kind": "execute", "rawInput": input})
	}
	for _, c := range []struct {
		engine, want string
		request      object
	}{
		{"codex", "", command(object{"command": "make"})},
		{"codex", "The build needs the network. May it run? password=(hidden)",
			air(command(object{"command": "make"}), "The build needs the network.\nMay it run? password=hunter2")},
		{"claude", "a rule asks for it", air(command(object{"command": "make", "description": "Build it"}), "Reason: a rule asks for it")},
		{"claude", "Build it", command(object{"command": "make", "description": "Build it"})},
		{"antigravity", "Build it", command(object{"CommandLine": "make", "toolSummary": "Build it"})},
	} {
		h, _ := headWith(t, c.engine, func(f *fake, _ <-chan struct{}) object {
			f.ask("session/request_permission", c.request)
			return object{"stopReason": "end_turn"}
		})
		s := start(t, h, c.engine)
		for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
			if e.Kind != KindQuestion {
				continue
			}
			if e.Question.Reason != c.want || !strings.HasSuffix(e.Question.Text, " wants to run this command:\nmake") {
				t.Errorf("%s: %+v", c.engine, e.Question)
			}
			h.Answer(s, e.Question.ID, e.Question.Choices[0].ID)
		}
	}
}

func TestMissingOffer(t *testing.T) {
	h := New()
	t.Setenv("PATH", t.TempDir())
	h.Connect(Needs{AdapterFolder: t.TempDir()})
	defer h.Stop()
	for _, e := range h.Engines() {
		if e.Install == nil || e.Button == nil || e.Button.Label != "Install "+e.Title {
			t.Fatal(e.Name)
		}
		if e.Name == "codex" {
			var line string
			err := e.Install(t.Context(), func(s string) { line = s })
			if err == nil || !strings.Contains(line, e.Title) || h.Engines()[1].Install == nil {
				t.Fatal(line, err)
			}
		}
	}
}
