//go:build linux

package tui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// openedClient answers the owner's operations on conversations without a
// provider and writes down which ones came.
type openedClient struct {
	*app.ExecutionHost
	last string // the owner's last conversation, "" when there is none
	came []string
}

func (c *openedClient) SessionOperation(_ context.Context, command control.SessionCommand) (control.SessionReply, error) {
	switch op := command.Operation.(type) {
	case control.ListSessions:
		list := &control.SessionList{Sessions: []control.SessionEntry{{Session: "of-codex", Provider: "codex", Own: true}}}
		if c.last != "" {
			list.Sessions = append(list.Sessions, control.SessionEntry{Session: control.Ref(c.last), Provider: "claude", Own: true})
		}
		return control.SessionReply{Sessions: list}, nil
	case control.NewSession:
		c.came = append(c.came, fmt.Sprintf("open %s", op.From))
		return control.SessionReply{Session: &control.SessionEntry{Session: "opened", Provider: op.Provider}}, nil
	case control.CopySession:
		c.came = append(c.came, "copy "+command.Session)
	}
	return control.SessionReply{}, fmt.Errorf("%w: enough for this test", model.ErrConflict)
}

// oneConversation knows a single earlier conversation of Claude.
type oneConversation struct{ *fakeAuthority }

func (oneConversation) ResolveNativeConversation(_ context.Context, provider, target string) (app.NativeConversation, error) {
	if provider != "claude" || target != "abc" {
		return app.NativeConversation{}, fmt.Errorf("unknown conversation %s of %s", target, provider)
	}
	return app.NativeConversation{ID: "native:claude:project:abc", Provider: "claude", SourceID: "abc"}, nil
}

// Every way to ask for a copy opens the conversation that was meant and then
// copies it; a copy of nothing in particular opens nothing.
func TestClaudeCopyOpensTheConversationThatWasMeant(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho 2.1.329\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	w, _ := realControlWorkspace(t, "SESSION-copy", false)
	w.terminal = &Terminal{isTerm: true, out: &bytes.Buffer{}, inFd: -1, outFd: -1}
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	client := &openedClient{ExecutionHost: w.executionHost}
	w.executionClient = client
	source := *w.controlSource()
	source.Authority = oneConversation{&fakeAuthority{}}
	w.controlOverride = &source
	named := app.EarlierConversationID(app.NativeConversation{ID: "native:claude:project:abc", Provider: "claude", SourceID: "abc"})

	command := func(words string) (string, error) { return w.cmd.Handle(t.Context(), "/claude "+words) }
	provider := func(words string) (string, error) {
		return w.openProviderCommand(t.Context(), "claude", strings.Fields(words))
	}
	for _, tc := range []struct {
		open        func(string) (string, error)
		words, last string
		came        []string
		says        string
	}{
		{command, "resume abc --fork-session", "", []string{"open " + named, "copy opened"}, ""},
		{command, "fork", "mine", []string{"open mine", "copy opened"}, ""},
		{command, "continue", "mine", []string{"open mine"}, ""},
		{command, "continue --fork-session", "mine", []string{"open mine", "copy opened"}, ""},
		{command, "resume --last --fork-session", "mine", []string{"open mine", "copy opened"}, ""},
		{provider, "--resume abc --fork-session", "", []string{"open " + named, "copy opened"}, ""},
		{provider, "--continue --fork-session", "mine", []string{"open mine", "copy opened"}, ""},
		{provider, "--continue --fork-session", "", nil, "there is no earlier conversation with Claude"},
		{provider, "--resume gone --fork-session", "mine", nil, "unknown conversation gone"},
		{provider, "--fork-session", "mine", nil, "Nothing was opened: name the conversation to copy; /claude sessions lists them"},
	} {
		client.last, client.came = tc.last, nil
		out, err := tc.open(tc.words)
		if err != nil {
			out += "\n" + err.Error()
		}
		if !slices.Equal(client.came, tc.came) || !strings.Contains(out, tc.says) {
			t.Errorf("%s: %q, says %q", tc.words, client.came, out)
		}
	}
}
