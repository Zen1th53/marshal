package engines

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Which modes change files without asking; whatever is not known counts as one that asks.
func TestChangesFreely(t *testing.T) {
	h, _ := playedHead(t, "walk.play")
	opened(t, h, Order{}) // it writes the script down
	for engine, free := range map[string][]string{"claude": {"acceptEdits", "auto", "bypassPermissions"}, "codex": {"workspace-write", "agent", "agent-full-access"},
		"antigravity": {"accept-edits", "auto"}, playedEngine: {"edits", "worker", "free"}} {
		all := h.Engines()
		list := all[slices.IndexFunc(all, func(e Engine) bool { return e.Name == engine })].Modes.List
		var got []string
		for _, m := range append(list, Mode{ID: "permission-profile:mine"}, Mode{}) {
			if h.ChangesFreely(engine, m.ID) {
				got = append(got, m.ID)
			}
		}
		if !slices.Equal(got, free) {
			t.Errorf("%s: %q", engine, got)
		}
	}
	if h.ChangesFreely("other", "auto") {
		t.Error("an engine that is not known")
	}
}

// The modes of each engine arrive in its words and order, the chosen one reaches it at
// the opening and in the open session, and what it changes itself is told.
func TestModes(t *testing.T) {
	for _, c := range []struct{ engine, usual, atOpening, later, itself string }{
		{"claude", "auto", "default", "bypassPermissions", "plan"},
		{"codex", "agent", "permission-profile:mine", "agent-full-access", "read-only"},
		{"antigravity", "default", "accept-edits", "auto", "plan"},
		{"antigravity over set_mode", "default", "accept-edits", "auto", "plan"},
	} {
		engine, legacy := strings.CutSuffix(c.engine, " over set_mode")
		h, f := headWith(t, engine, func(*fake, <-chan struct{}) object { return object{"stopReason": "end_turn"} })
		f.legacyOpts = legacy
		of := func() Modes {
			all := h.Engines()
			return all[slices.IndexFunc(all, func(e Engine) bool { return e.Name == engine })].Modes
		}
		before := of()
		if before.Told || before.Usual != c.usual || len(before.List) < 4 || before.Now != "" {
			t.Errorf("%s: before a session: %+v", c.engine, before)
		}
		for i, m := range before.List { // what stands in the code is what the engine tells
			if told := f.modes()[i]; m.ID != told.ID || m.Name != told.Name || m.About != told.About && m.About != "" {
				t.Errorf("%s: %+v is told as %+v", c.engine, m, told)
			}
		}
		news := make(chan Modes, 5)
		s, failed := h.OpenTelling(context.Background(), Order{Engine: engine, Folder: t.TempDir(), Mode: c.atOpening, ModesChanged: func(m Modes) { news <- m }}, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		want := Modes{List: f.modes(), Usual: c.usual, Now: c.atOpening, Told: true}
		equal := func(what string, got Modes) {
			t.Helper()
			if !slices.Equal(got.List, want.List) || got.Usual != want.Usual || got.Now != want.Now || !got.Told {
				t.Errorf("%s: %s: %+v", c.engine, what, got)
			}
		}
		equal("opened", h.Modes(s))
		if f.mode != c.atOpening || len(h.Notes(s)) != 0 {
			t.Errorf("%s: opened in %s, %q", c.engine, f.mode, h.Notes(s))
		}
		for range h.Send(context.Background(), s, Message{Text: "One."}) {
		}
		want.Now = c.later
		now, failed := h.SetMode(context.Background(), s, c.later)
		equal("changed", now)
		if failed != nil || f.mode != c.later {
			t.Errorf("%s: %+v, in %s", c.engine, failed, f.mode)
		}
		if _, failed = h.SetMode(context.Background(), s, "nothing"); failed == nil || !strings.Contains(failed.Text, "does not offer the mode nothing") {
			t.Errorf("%s: %+v", c.engine, failed)
		}
		want.Now = c.itself
		f.update("current_mode_update", object{"currentModeId": c.itself}) // between two messages
		select {
		case m := <-news:
			equal("told", m)
		case <-time.After(5 * time.Second):
			t.Errorf("%s: the change was not told", c.engine)
		}
		want.Now = ""
		equal("in the list of engines", of())

		h.Close(s)
		if _, failed = h.SetMode(context.Background(), s, c.later); failed == nil {
			t.Errorf("%s: a closed session changed its mode", c.engine)
		}
	}
}

// An engine can take another mode than the chosen one. The session goes on, and says so.
func TestAnotherMode(t *testing.T) {
	for engine, instead := range map[string]string{"claude": "acceptEdits", "antigravity": "accept-edits"} {
		h, f := headWith(t, engine, nil)
		f.mode = "default" // Selecting Auto requires a change on both engines.
		f.instead, f.legacyOpts = instead, engine == "antigravity"
		s, failed := h.OpenTelling(context.Background(), Order{Engine: engine, Folder: t.TempDir(), Mode: "auto"}, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		if notes := h.Notes(s); h.Modes(s).Usual != "default" || h.Modes(s).Now != instead || len(notes) != 1 || !strings.Contains(notes[0], "did not take the mode Auto and is in Accept edits instead.") {
			t.Errorf("%s: %+v, %q", engine, h.Modes(s), notes)
		}
		if now, failed := h.SetMode(context.Background(), s, "plan"); failed != nil || now.Now != instead {
			t.Errorf("%s: %+v, %+v", engine, now, failed)
		}
	}
	h, _ := headWith(t, "codex", nil)
	if _, failed := h.OpenTelling(context.Background(), Order{Engine: "codex", Folder: t.TempDir(), Mode: "gone"}, nil); failed == nil || failed.Text != "Codex does not offer the mode gone here." {
		t.Errorf("%+v", failed)
	}
	h, f := headWith(t, "claude", nil)
	s := start(t, h, "claude")
	f.mu.Lock()
	f.refuse = map[string]object{"session/set_config_option": {"code": -32603, "message": "Cannot set permission mode to auto: auto mode disabled by settings"}}
	f.mu.Unlock()
	if now, failed := h.SetMode(context.Background(), s, "auto"); failed == nil || !strings.Contains(failed.Text, "disabled by settings") || now.Now != "auto" {
		t.Errorf("%+v, %+v", now, failed)
	}
}

// Marshal starts the engines without a word about permissions, whatever the user's
// settings say, and every request of theirs is a question.
func TestMarshalDecidesNothing(t *testing.T) {
	for _, engine := range []string{"claude", "codex", "antigravity"} {
		var got []any
		h, f := headWith(t, engine, func(f *fake, _ <-chan struct{}) object {
			for i, fields := range []object{
				{"kind": "execute", "rawInput": object{"command": "touch /tmp/x"}},
				{"kind": "edit", "rawInput": object{"file_path": "/a.txt", "content": "x"}},
			} {
				fields["toolCallId"] = string(rune('a' + i))
				got = append(got, chosen(f.ask("session/request_permission", call(fields))))
			}
			f.text("agent_message_chunk", "m1", "Done.")
			return object{"stopReason": "end_turn"}
		})
		if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), []byte("approval_policy = \"untrusted\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		s := start(t, h, engine)
		for _, entry := range f.env {
			for _, name := range []string{"CODEX_CONFIG", "INITIAL_AGENT_MODE", "CODEX_ACP_EXTERNAL_SANDBOX"} {
				if strings.HasPrefix(entry, name+"=") {
					t.Errorf("%s gets %s", engine, entry)
				}
			}
		}
		if meta, _ := f.opened["_meta"].(object); engine == "claude" {
			if options := meta["claudeCode"].(object)["options"].(object); len(options) != 2 || options["model"] != "opus" || len(options["settings"].(object)) != 1 { // that of TestUnsigned
				t.Errorf("Claude Code gets %v", options)
			}
		}
		asked := 0
		seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { asked++; return "Yes" })
		if asked != 2 || !slices.Equal(got, []any{"yes", "yes"}) {
			t.Errorf("%s: asked %d times, %q", engine, asked, got)
		}
	}
}

// After a plan the user can choose each mode that Claude Code offers to go on in.
func TestPlanAnswers(t *testing.T) {
	var got any
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		got = chosen(f.ask("session/request_permission", object{"toolCall": object{"toolCallId": "p", "name": "ExitPlanMode", "rawInput": object{"plan": "Do it."}}, "options": []object{
			{"optionId": "auto", "name": "Yes, and use auto mode", "kind": "allow_always"},
			{"optionId": "default", "name": "Yes, manually approve edits", "kind": "allow_once"},
			{"optionId": "no", "name": "No, keep planning", "kind": "reject_once"}}}))
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { return "Yes, and use auto mode" })
	if got != "auto" {
		t.Errorf("the engine got %v", got)
	}
}

func TestPlanStaysWithItsSession(t *testing.T) {
	for _, order := range []Order{{Advises: true}, {Resume: "e1"}, {Resume: "e1", Copy: true}} {
		h, f := headWith(t, "claude", nil)
		f.mode = "plan"
		order.Engine, order.Folder = "claude", t.TempDir()
		s, failed := h.OpenTelling(t.Context(), order, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		if got := h.Modes(s).Now; got != "plan" {
			t.Errorf("session mode = %q, want plan", got)
		}
		if got := h.Engines()[0].Modes; got.Usual != "auto" || got.Told {
			t.Errorf("adviser %t, resume %q, copy %t changed new conversations to %q (told %t)", order.Advises, order.Resume, order.Copy, got.Usual, got.Told)
		}
	}
}

func TestResumeKeepsCurrentModeWithoutSettingItAgain(t *testing.T) {
	h, f := headWith(t, "claude", nil)
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "claude", Folder: t.TempDir(), Resume: "e1", Mode: "auto"}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if got := h.Modes(s).Now; got != "auto" || slices.Contains(f.chosen, "mode=auto") {
		t.Errorf("resumed in %q with requests %q", got, f.chosen)
	}
}

func TestNewConversationAfterAnAdviser(t *testing.T) {
	h, _ := headWith(t, "claude", nil)
	folder := t.TempDir()
	open := func(order Order) Session {
		t.Helper()
		order.Engine, order.Folder = "claude", folder
		s, failed := h.OpenTelling(t.Context(), order, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		return s
	}

	lead := open(Order{})
	anew(h, "claude", func(f *fake) { f.mode = "plan" })
	adviser := open(Order{Advises: true, Model: "haiku"})
	if got := h.Modes(adviser).Now; got != "plan" {
		t.Fatalf("adviser is in %q, want plan", got)
	}
	offered := h.Engines()[0].Modes
	if !offered.Told || offered.Usual != "auto" {
		t.Fatalf("after advice the usual mode is %q (told %t), want confirmed auto", offered.Usual, offered.Told)
	}

	anew(h, "claude", func(f *fake) { f.mode = "auto" })
	next := open(Order{Mode: offered.Usual})
	if first, second := h.Modes(lead).Now, h.Modes(next).Now; first != "auto" || second != "auto" {
		t.Errorf("lead modes are %q and %q, want auto in both conversations", first, second)
	}
}
