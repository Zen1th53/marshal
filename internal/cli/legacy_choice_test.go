package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/legacycentre"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

const syntheticAttach = "tmux -S '/tmp/synthetic/default' attach -t '=marshal-synthetic'"

func TestLegacyChoice(t *testing.T) {
	running := legacycentre.Centre{State: legacycentre.Running}
	held := legacycentre.Centre{State: legacycentre.Held}
	gone := legacycentre.Centre{}
	chat := legacycentre.Centre{State: legacycentre.Leftover, Processes: []legacycentre.Process{{PID: 4242, Kind: legacycentre.Chat, Provider: "claude"}}}
	worker := legacycentre.Centre{State: legacycentre.Leftover, Processes: []legacycentre.Process{{PID: 4343, Kind: legacycentre.Worker, Proven: true}}}

	for _, test := range []struct {
		name     string
		found    []legacycentre.Centre // one answer for each look
		input    string
		terminal bool
		stopErr  error
		want     legacyChoice
		stops    int
		fails    bool
		says     []string
	}{
		{name: "nothing there", found: []legacycentre.Centre{gone}, terminal: true, want: legacyOpen},
		{name: "finish there", found: []legacycentre.Centre{running}, input: "1\n", terminal: true, want: legacyLeave, says: []string{syntheticAttach, "keeps running"}},
		{name: "finish there is the default", found: []legacycentre.Centre{running}, input: "\n", terminal: true, want: legacyLeave},
		{name: "input ends", found: []legacycentre.Centre{running}, terminal: true, want: legacyLeave},
		{name: "stop, confirmed", found: []legacycentre.Centre{running, gone}, input: "2\ny\n", terminal: true, want: legacyOpen, stops: 1, says: []string{"has stopped"}},
		{name: "stop after a typing error", found: []legacycentre.Centre{running, gone}, input: "x\n2\nyes\n", terminal: true, want: legacyOpen, stops: 1},
		{name: "stop, not confirmed", found: []legacycentre.Centre{running}, input: "2\nn\n", terminal: true, want: legacyLeave, says: []string{"Nothing was stopped"}},
		{name: "stop, confirmation is not the default", found: []legacycentre.Centre{running}, input: "2\n\n", terminal: true, want: legacyLeave},
		{name: "stop, input ends at the confirmation", found: []legacycentre.Centre{running}, input: "2\n", terminal: true, want: legacyLeave},
		{name: "stop fails", found: []legacycentre.Centre{running}, input: "2\ny\n", terminal: true, stopErr: errors.New("still running"), want: legacyLeave, stops: 1, fails: true},
		{name: "stopped, its chat stays", found: []legacycentre.Centre{running, chat}, input: "2\ny\n1\n", terminal: true, want: legacyOpenNewConversation, stops: 1, says: []string{"process 4242"}},
		{name: "stopped, something else holds the project", found: []legacycentre.Centre{running, held}, input: "2\ny\n", terminal: true, want: legacyLeave, stops: 1, says: []string{"Another Marshal"}},
		{name: "running, no terminal", found: []legacycentre.Centre{running}, input: "2\ny\n", want: legacyLeave, says: []string{syntheticAttach, "Nothing was changed"}},
		{name: "held by something unknown", found: []legacycentre.Centre{held}, input: "2\ny\n", terminal: true, want: legacyLeave, says: []string{"Another Marshal"}},
		{name: "old chat, new conversation", found: []legacycentre.Centre{chat}, input: "1\n", terminal: true, want: legacyOpenNewConversation, says: []string{"The chat (claude) of an older Marshal may still be running: process 4242", syntheticAttach}},
		{name: "old chat, not now", found: []legacycentre.Centre{chat}, input: "2\n", terminal: true, want: legacyLeave},
		{name: "old chat, no terminal", found: []legacycentre.Centre{chat}, input: "1\n", want: legacyLeave, says: []string{"not continued", "Nothing was changed"}},
		{name: "old worker only", found: []legacycentre.Centre{worker}, terminal: true, want: legacyOpen, says: []string{"A worker of an older Marshal is still running: process 4343"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			shim := tmuxshim.Install(t)
			looks, stops := 0, 0
			detect, stop, commands, interactive := legacyDetect, legacyStop, legacyCommands, legacyInteractive
			t.Cleanup(func() {
				legacyDetect, legacyStop, legacyCommands, legacyInteractive = detect, stop, commands, interactive
			})
			legacyDetect = func(string) (legacycentre.Centre, error) {
				looks++
				if looks > len(test.found) {
					t.Fatal("looked once more than expected")
				}
				return test.found[looks-1], nil
			}
			legacyStop = func(legacycentre.Centre, context.Context) error { stops++; return test.stopErr }
			legacyCommands = func(legacycentre.Centre) []string { return []string{syntheticAttach} }
			legacyInteractive = func(*command) bool { return test.terminal }

			var said bytes.Buffer
			c := &command{stdin: strings.NewReader(test.input), stdout: io.Discard, stderr: &said}
			got, err := c.chooseLegacyCentre(t.Context(), t.TempDir())
			if got != test.want || (err != nil) != test.fails || stops != test.stops || looks != len(test.found) {
				t.Errorf("choice %d, want %d; stops %d, want %d; looks %d; %v\n%s", got, test.want, stops, test.stops, looks, err, &said)
			}
			for _, text := range test.says {
				if !strings.Contains(said.String(), text) {
					t.Errorf("does not say %q:\n%s", text, &said)
				}
			}
			shim.AssertNoCalls()
		})
	}
}

func TestLegacyChoiceStopsWhenItCannotLook(t *testing.T) {
	detect := legacyDetect
	t.Cleanup(func() { legacyDetect = detect })
	legacyDetect = func(string) (legacycentre.Centre, error) { return legacycentre.Centre{}, errors.New("synthetic") }
	c := &command{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
	if got, err := c.chooseLegacyCentre(t.Context(), t.TempDir()); got != legacyLeave || err == nil {
		t.Errorf("choice %d, %v", got, err)
	}
}

// Without a server that answers, the owner is still told where to go.
func TestLegacyChoiceWithoutAttachCommand(t *testing.T) {
	commands := legacyCommands
	t.Cleanup(func() { legacyCommands = commands })
	legacyCommands = func(legacycentre.Centre) []string { return nil }
	var said bytes.Buffer
	c := &command{stdout: io.Discard, stderr: &said}
	c.printLegacyCommands(legacycentre.Centre{}, "", "Go to the terminal where it is open.")
	if said.String() != "Go to the terminal where it is open.\n" {
		t.Errorf("%q", &said)
	}
}

func TestStopFromTheOlderMarshalsOwnWindowWarns(t *testing.T) {
	commands, interactive := legacyCommands, legacyInteractive
	t.Cleanup(func() { legacyCommands, legacyInteractive = commands, interactive })
	legacyCommands = func(legacycentre.Centre) []string { return nil }
	legacyInteractive = func(*command) bool { return true }
	for _, inside := range []string{"", "synthetic-window"} {
		t.Setenv(centreInstanceEnv, inside)
		var out strings.Builder
		c := &command{stderr: &out}
		c.askLegacyStop(legacycentre.Centre{State: legacycentre.Running}, bufio.NewReader(strings.NewReader("1\n")))
		if strings.Contains(out.String(), "This window belongs to it") != (inside != "") {
			t.Fatalf("window %q: %s", inside, out.String())
		}
	}
}
