package tui

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
)

// fakeClaudePane is a Claude Code input box behind a chatRunner. While busy
// it keeps showing its dim suggestion and does not draw a paste; once the
// turn ends it draws the pasted text (the captured mac frame) and Enter
// submits it, leaving the empty suggestion frame.
type fakeClaudePane struct {
	mu           sync.Mutex
	suggestion   string
	typed        string
	busy         bool
	pasted       string
	pastes       int
	enters       int
	submitted    []string
	cmds         []string
	drawnFrame   string
	pasteOption  string
	emptyOnEnter string
}

func (f *fakeClaudePane) frame() string {
	if f.pasted != "" && !f.busy {
		return f.drawnFrame
	}
	return f.suggestion
}

func (f *fakeClaudePane) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, strings.Join(args, " "))
	switch args[0] {
	case "display-message":
		return []byte("%7 0 0\n"), nil
	case "capture-pane":
		fr := f.frame()
		for _, a := range args {
			if a == "-e" {
				return []byte(fr), nil
			}
		}
		return []byte(StripANSI(fr)), nil
	case "set-buffer":
		f.typed = args[len(args)-1]
	case "paste-buffer":
		f.pastes++
		f.pasted = f.typed
	case "send-keys":
		f.enters++
		if f.pasted != "" && !f.busy {
			f.submitted = append(f.submitted, f.pasted)
			f.pasted = ""
		}
	case "set-option":
		if len(args) > 2 && args[2] != "-u" {
			f.pasteOption = args[len(args)-1]
		}
	case "show-options":
		return []byte(f.pasteOption), nil
	}
	return nil, nil
}

func readFrame(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A dim suggestion in an empty Claude input is not the owner's text: the
// delivery sees an idle prompt, and awaiting a paste keeps waiting over it.
func TestDimSuggestionIsNotOwnerText(t *testing.T) {
	sugg := readFrame(t, "mac_frame_suggestion.txt")
	if !composerClear(composerDialectFor("claude"), sugg) || !chatPromptIdle(sugg) {
		t.Fatal("a dim suggestion was read as owner text")
	}
	text := "Start from main, land on main"
	drawn := readFrame(t, "mac_frame.txt")
	if composerClear(composerDialectFor("claude"), drawn) || !ownChatComposer(drawn, text) {
		t.Fatal("the pasted answer was not read as ours")
	}
}

func ownPasteAskLine(question, choices string) string {
	data, err := json.Marshal(map[string]string{"action": "ask", "question": question, "choices": choices})
	if err != nil {
		panic(err)
	}
	return marshalProposalPrefix + string(data)
}
