package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// Every earlier conversation in the owner's list has a title that he knows it
// by: the one he gave it, the provider's own one, or the start of his first
// message. Texts that a program wrote are no title.
func TestTitlesOfEarlierConversations(t *testing.T) {
	hostTestHome(t)
	for _, name := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "XDG_DATA_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	data := t.TempDir()
	t.Setenv("MARSHAL_OPENCODE_DB", filepath.Join(data, "opencode.db"))
	root := diffTestRepo(t)
	h := serveTestHost(t, root)

	write := func(path string, lines ...any) {
		t.Helper()
		var text []byte
		for _, line := range lines {
			raw, err := json.Marshal(line)
			if err != nil {
				t.Fatal(err)
			}
			text = append(append(text, raw...), '\n')
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	type m = map[string]any

	claude := nativeInventoryFolder("claude", h.runtime.ProjectRoot())
	said := func(id, text string) m {
		return m{"type": "user", "sessionId": id, "cwd": root, "message": m{"role": "user", "content": text}}
	}
	write(filepath.Join(claude, "c1.jsonl"), said("c1", "<command-name>/clear</command-name>"), said("c1", "Explain the parser\nin detail"))
	write(filepath.Join(claude, "c2.jsonl"), said("c2", "hello"), m{"type": "ai-title", "aiTitle": "Repair the parser", "sessionId": "c2"})
	write(filepath.Join(claude, "c3.jsonl"), said("c3", "hello"),
		m{"type": "custom-title", "customTitle": "My parser", "sessionId": "c3"}, m{"type": "ai-title", "aiTitle": "Repair the parser", "sessionId": "c3"})

	codex := filepath.Join(os.Getenv("CODEX_HOME"), "sessions")
	wrote := func(text string) m {
		return m{"type": "event_msg", "payload": m{"type": "user_message", "message": text}}
	}
	write(filepath.Join(codex, "x1.jsonl"), m{"type": "session_meta", "payload": m{"id": "x1", "cwd": root}},
		wrote("<environment_context>"), wrote("Review the lexer"), wrote("and go on"))

	bin := t.TempDir()
	listing, err := json.Marshal([]m{{"id": "o1", "directory": root, "title": "Tidy the tests", "updated": time.Now().UnixMilli()},
		{"id": "o2", "directory": t.TempDir(), "title": "Another project", "updated": time.Now().UnixMilli()}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\nprintf '%s\\n' '"+string(listing)+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, folder := range []string{claude, codex, data} {
		grantTestRead(t, h.runtime, folder)
	}

	// The provider's own list is not shown for this one: the title comes from
	// the conversation that was held here.
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "a1", Provider: "antigravity", Driver: driver.factory()})
	if err != nil {
		t.Fatal(err)
	}
	(&hostChat{HostSession: session, t: t, host: h, driver: driver}).turn("first", "an answer")
	if err := h.Sessions().CloseSession("a1"); err != nil {
		t.Fatal(err)
	}

	reply, err := h.operation("", control.ListSessions{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"claude Explain the parser in detail": "c1", "claude Repair the parser": "c2", "claude My parser": "c3",
		"codex Review the lexer": "x1", "opencode Tidy the tests": "o1", "antigravity text of first": "a1"}
	for _, entry := range reply.Sessions.Sessions {
		title := string(entry.Provider) + " " + string(entry.Title)
		if want[title] == "" {
			t.Errorf("the list has %q", title)
		}
		delete(want, title)
	}
	for title, id := range want {
		t.Errorf("%s is not in the list as %q; notes %q", id, title, reply.Sessions.Notes)
	}
}
