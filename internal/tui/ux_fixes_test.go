//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestMarshalTypoGuard(t *testing.T) {
	for _, tc := range []struct{ word, suggestion string }{
		{"setings", "settings"}, {"aprove", "approve"}, {"stat", "status"},
		{"SETINGS", "settings"}, {"stauts", "status"}, {"sett", "settings"},
	} {
		t.Run(tc.word, func(t *testing.T) {
			ws := NewWorkspace(nil, "proj", "sess-1")
			got, err := (&CommandHandler{ws: ws}).handleMarshal(context.Background(), []string{tc.word})
			// v0.9.2: /goal and /help are the one command each (CHANGELOG 0.9.2 "Say it in the chat").
			want := "Nothing was run. Did you mean /marshal " + tc.suggestion + "?\n  Type /goal <sentence> to set a goal, or /help all."
			if err != nil || got != want {
				t.Errorf("marshal %s = %q, %v; want %q", tc.word, got, err, want)
			}
			if ws.marshal != nil || ws.marshalPanel() != nil {
				t.Fatal("typo started a Marshal run")
			}
		})
	}
}

func TestMarshalGoalsStillStartPlanning(t *testing.T) {
	for _, goal := range []string{"add a remove command", "refactor", "setings please"} {
		t.Run(goal, func(t *testing.T) {
			// Planning needs a real project runtime; provider execution stays isolated.
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			_, ws, _ := acceptanceWorkspace(t)
			t.Setenv("PATH", t.TempDir())
			t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
			got, err := (&CommandHandler{ws: ws}).handleMarshal(context.Background(), strings.Fields(goal))
			if editionExtreme {
				// With no saved planner, selection stops before binary lookup.
				if got != "" || err == nil || err.Error() != marshal.NoProviderBlocker {
					t.Fatalf("missing planner: %q, %v", got, err)
				}
				// A saved choice reaches the Auto planner's binary lookup.
				if err := ws.savePlannerChoice(ws.providerRoot(), "codex"); err != nil {
					t.Fatal(err)
				}
				got, err = (&CommandHandler{ws: ws}).handleMarshal(context.Background(), strings.Fields(goal))
				if strings.HasPrefix(got, "Nothing was run") || err == nil || !strings.Contains(err.Error(), "binary missing from PATH") {
					t.Fatalf("goal did not reach the Auto planner: %q, %v", got, err)
				}
				return
			}
			if err != nil || got != "The Marshal is drafting a plan for: "+goal {
				t.Fatalf("goal = %q, %v", got, err)
			}
			if ws.marshal == nil || ws.marshalPanel() == nil || ws.marshalPanel().RunID == "" {
				t.Fatal("goal did not start a Marshal run")
			}
			ws.marshalStop()
			deadline := time.Now().Add(5 * time.Second)
			for {
				ws.marshal.mu.Lock()
				busy := ws.marshal.busy
				ws.marshal.mu.Unlock()
				if !busy {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("planning did not stop")
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}

func TestBareMarshalShowsStatusAndUsage(t *testing.T) {
	ws := NewWorkspace(nil, "proj", "sess-1")
	h := &CommandHandler{ws: ws}
	for _, panel := range []*MarshalPanel{nil, {RunID: "RUN-test", Note: "waiting for approval"}} {
		ws.state.Marshal = panel
		got, err := h.handleMarshal(context.Background(), nil)
		want := marshalStatusText(panel) + "\n\n" + marshalUsage
		if err != nil || got != want {
			t.Fatalf("bare marshal = %q, %v; want %q", got, err, want)
		}
		if ws.marshal != nil {
			t.Fatal("bare marshal created a model session")
		}
	}
	if !strings.Contains(marshalUsage, "/marshal                         Show status and usage") {
		t.Fatal("usage still advertises a conversation")
	}
	if _, err := h.handleMarshal(context.Background(), []string{"chat"}); err == nil || !strings.Contains(err.Error(), "runtime") {
		t.Fatalf("explicit chat did not reach conversation: %v", err)
	}
}

func TestMarshalCompletionListsEverySubcommand(t *testing.T) {
	ws := NewWorkspace(nil, "proj", "sess-1")
	// v0.9.2 ("One Stop, one Continue"; "/status is one command"): Stop and
	// Continue are Ctrl+X / /stop and continue, and status is /status, so the
	// /marshal reference no longer lists status, stop, pause, resume or
	// approve-task (they still run when typed).
	want := []string{"chat", "architecture", "web", "draft", "use-plan", "approve", "close", "amend", "accept", "return", "retry", "reassign", "cancel", "model", "import", "settings", "help", "models", "deliver", "plan-show", "plan-approve", "plan-amend"}
	_, matches := ws.completer.Suggest("/marshal ", len("/marshal "))
	if len(matches) == 0 || matches[0] != "chat" {
		t.Errorf("first suggestion = %v, want chat", matches)
	}
	got := ws.completer.ctx.Subcommands["/marshal"]
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("subcommands = %v, want %v", got, want)
	}
}

func TestMemoryConfigurationAvailableWithoutStore(t *testing.T) {
	ws := NewWorkspace(nil, "proj", "sess-1")
	ws.workDir = t.TempDir()
	h := &CommandHandler{ws: ws}
	for _, args := range [][]string{{"inject"}, {"peers"}} {
		got, err := h.handleMemory(context.Background(), args, "/memory "+args[0])
		if err != nil || got == "Store unavailable" {
			t.Fatalf("memory %s = %q, %v", args[0], got, err)
		}
	}
}

func TestComposerHintsDescribeEnter(t *testing.T) {
	ws := NewWorkspace(nil, "proj", "sess-1")
	help := (&CommandHandler{ws: ws}).helpText()
	if strings.Contains(help, "never submits") || !strings.Contains(help, "finished command") {
		t.Fatalf("misleading Enter help: %s", help)
	}
	popup := strings.Join(renderCompletionPopup([]string{"chat", "settings"}, 0, nil, 160), "\n")
	if strings.Contains(popup, "Enter run") || !strings.Contains(popup, "Enter accept/run") {
		t.Fatalf("misleading popup hint: %s", popup)
	}
}

func TestMarshalActionsRejectExtraArguments(t *testing.T) {
	ws := NewWorkspace(nil, "proj", "sess-1")
	h := &CommandHandler{ws: ws}
	for _, sub := range []string{"help", "status", "approve", "close", "resume", "pause"} {
		got, err := h.handleMarshal(context.Background(), []string{sub, "unexpected"})
		if err == nil || err.Error() != "usage: /marshal "+sub {
			t.Errorf("marshal %s unexpected = %q, %v", sub, got, err)
		}
	}
	// One word after stop names a task or a chat order (CHANGELOG:
	// "`/marshal stop order-5` works again ... Anything else gets one line
	// that names both forms"); two words get that line.
	if got, err := h.handleMarshal(context.Background(), []string{"stop", "unexpected", "words"}); err == nil || err.Error() != stopUsage {
		t.Errorf("marshal stop unexpected words = %q, %v", got, err)
	}
	if ws.marshal != nil {
		t.Fatal("malformed action touched Marshal session")
	}
}

func TestMemoryInjectRejectsExtraArguments(t *testing.T) {
	ws := NewWorkspace(nil, "proj", "sess-1")
	ws.workDir = t.TempDir()
	h := &CommandHandler{ws: ws}
	for _, args := range [][]string{{"off", "unexpected"}, {"clear", "unexpected"}, {"preview", "claude", "unexpected"}} {
		got, err := h.handleMemoryInject(context.Background(), args)
		if err != nil || !strings.HasPrefix(got, "Usage: /memory inject") {
			t.Errorf("inject %v = %q, %v", args, got, err)
		}
	}
	if got := loadInjectChannel(ws.workDir); got != injectAuto {
		t.Fatalf("malformed command changed channel to %s", got)
	}
}
