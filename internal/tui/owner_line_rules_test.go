//go:build linux

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/rivo/uniseg"
)

// A failure stands above the prompt in whole words, once, also in a narrow window.
func TestFailureRowsAboveANarrowPrompt(t *testing.T) {
	const failure = "/view didn't work: the synthetic conversation could not be opened, because its folder is not there any more. Choose another one."
	c := new(consoleStatus)
	for _, cols := range []int{60, 80} {
		v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), failure: failure, status: failure, statusTone: "failed"}
		rows := c.answerRows(v, console.View{Cols: cols, Rows: 24})
		for _, row := range rows {
			if uniseg.StringWidth(StripANSI(row)) > cols {
				t.Errorf("%d columns: %q is too wide", cols, row)
			}
		}
		if got := strings.Join(strings.Fields(StripANSI(strings.Join(rows, " "))), " "); got != failure {
			t.Errorf("%d columns: %q", cols, got)
		}
		v.status, v.statusTone = "Saved.", ""
		if got := StripANSI(strings.Join(c.answerRows(v, console.View{Cols: cols, Rows: 24}), " ")); !strings.Contains(got, "any more.") || !strings.Contains(got, "Saved.") {
			t.Errorf("%d columns: beside another answer: %q", cols, got)
		}
	}
}

// Alt+P from the Board's editor joins both drafts and keeps the caret in the
// word that was being typed.
func TestPickerFromTheBoardEditorJoinsBothDrafts(t *testing.T) {
	w, _, _ := offeredComposer(t, control.SessionFacts{Provider: "claude",
		Model: control.Choices{Current: "fast", Options: []control.Choice{{ID: "fast", Name: "Fast"}, {ID: "deep", Name: "Deep"}}}})
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.frameLinesFull(120, 40)
	w.chat.mu.Lock()
	w.chat.view.SetDraft("first half", 0)
	w.chat.mu.Unlock()
	w.focusNativeChat(false)
	w.composer.SetText("second half")
	w.handleDockedChatKey(t.Context(), KeyEvent{Type: KeyAltP, Raw: []byte("\x1bp")})
	text, caret, _ := w.composerDraft()
	if text != "first half second half" || w.composer.Text() != "" {
		t.Errorf("the drafts became %q and %q", text, w.composer.Text())
	}
	if caret != len([]rune(text)) {
		t.Errorf("the caret is at %d of %q", caret, text)
	}
}

// An Enter that came too soon only counts anew: the next one leaves.
func TestEnterAgainAfterATooEarlyOneLeaves(t *testing.T) {
	w := quitTestWorkspace(t)
	at := time.Now()
	press := func(after time.Duration) bool {
		return w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter, At: at.Add(after)})
	}
	w.requestQuitKey(t.Context(), KeyEvent{Type: KeyRune, Rune: 'q', At: at})
	if press(keySettle) {
		t.Fatal("the early Enter left")
	}
	kind, hold := w.quitAsking()
	if s := quitAskStatus(kind, hold); kind != quitAskQuit || !strings.HasPrefix(s, "That Enter came too soon. Press it once more to leave") {
		t.Fatalf("after the early Enter: %v %q", kind, s)
	}
	if press(keySettle + confirmPause/2) {
		t.Fatal("a held Enter left")
	}
	if !press(keySettle + confirmPause/2 + confirmPause) {
		t.Fatal("the second Enter did not leave")
	}
}

// A tool's structured failure gives its own sentence.
func TestToolFailureReasonInAStructuredAnswer(t *testing.T) {
	for payload, want := range map[string]string{
		`{"message":"no such file"}`:                         "no such file",
		`{"message":" ","reason":"the folder is read-only"}`: "the folder is read-only",
		`{"error":"not signed in"}`:                          "not signed in",
		`{"error":{"code":7,"message":"too many calls"}}`:    "too many calls",
		`{"error":{"error":{"reason":"nested"}}}`:            "nested",
		`{"error":7}`:         "",
		`{"message":["a"]}`:   "",
		`{"ok":false}`:        "",
		`["message","words"]`: "",
	} {
		if got := payloadReason(json.RawMessage(payload)); got != want {
			t.Errorf("%s gives %q, want %q", payload, got, want)
		}
		line := want
		if line == "" {
			line = "failed"
		}
		if got := failedToolReason(payload, nil); got != line {
			t.Errorf("the failure of %s reads %q, want %q", payload, got, line)
		}
	}
}

// failingFiles is a host whose file searches fail while broken is set.
type failingFiles struct {
	*composerHost
	mu       sync.Mutex
	broken   bool
	searches []time.Time
}

func (h *failingFiles) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if _, ok := c.Operation.(control.FindFiles); ok {
		h.mu.Lock()
		h.searches = append(h.searches, time.Now())
		broken := h.broken
		h.mu.Unlock()
		if broken {
			return control.SessionReply{}, errors.New("synthetic Git failure")
		}
	}
	return h.composerHost.SessionOperation(ctx, c)
}

// After a file search that failed the next one waits, and then answers.
func TestFileSearchRestsAfterAFailure(t *testing.T) {
	w, host, _ := offeredComposer(t, control.SessionFacts{Provider: "claude"})
	h := &failingFiles{composerHost: host, broken: true}
	w.executionClient = h
	var mu sync.Mutex
	s := &composerState{search: 1}
	w.searchFiles(t.Context(), &mu, s, 1, "pl")
	if s.searching || s.note != "The files could not be searched. You can go on typing the name." || !s.searchAfter.After(time.Now()) {
		t.Fatalf("after the failure: %+v", s)
	}
	h.mu.Lock()
	h.broken = false
	failed := h.searches[len(h.searches)-1]
	asked := len(h.searches)
	h.mu.Unlock()
	s.search = 2
	w.searchFiles(t.Context(), &mu, s, 2, "pla")
	if len(s.rows) != 1 || s.rows[0].text != "docs/a plan.md" || s.note != "" {
		t.Errorf("after the rest: %+v", s)
	}
	if len(h.searches) != asked+1 || h.searches[asked].Sub(failed) < composerRest {
		t.Errorf("searched again after %v", h.searches[len(h.searches)-1].Sub(failed))
	}
	s.search = 4
	w.searchFiles(t.Context(), &mu, s, 3, "old")
	if len(h.searches) != asked+1 {
		t.Error("a search the owner has typed past still ran")
	}
}

// A window follows each Check again in the host once, and only one that is
// newer than what it knows itself.
func TestWindowFollowsACheckInTheHostOnce(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	defer setup.Publish(setup.Current())
	w := quitTestWorkspace(t)
	t.Cleanup(w.Close)
	s := &w.v2m
	start := time.Now().Add(-time.Minute)
	rechecked := func() time.Time {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.rechecked
	}
	settle := func() {
		chatWaitFor(t, "the check to end", func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return !s.running
		})
	}
	w.followHostRecheck(start.Add(time.Second)) // nothing was looked at here yet
	if !rechecked().IsZero() || !s.hostRechecked.IsZero() {
		t.Fatal("a window without a first look followed")
	}
	s.at = start
	w.followHostRecheck(time.Time{})
	w.followHostRecheck(start.Add(-time.Second))
	settle()
	if !rechecked().IsZero() {
		t.Fatal("an older check was followed")
	}
	w.followHostRecheck(start.Add(time.Second))
	chatWaitFor(t, "the window's own look", func() bool { return !rechecked().IsZero() })
	settle()
	first := rechecked()
	w.followHostRecheck(start.Add(time.Second))
	w.followHostRecheck(start.Add(2 * time.Second)) // older than the window's own look
	settle()
	if got := rechecked(); !got.Equal(first) {
		t.Errorf("the same check was followed again at %v", got)
	}
}

// Without a temperature the CPU title still says how busy the processor is, and
// nothing that is not known.
func TestCPUWorkWithoutATemperature(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true)}
	a := hostwatch.Sample{CPUTicksTotal: 1000, CPUTicksIdle: 900, CPUTicksKnown: true}
	b := hostwatch.Sample{CPUTicksTotal: 2000, CPUTicksIdle: 1650, CPUTicksKnown: true}
	loaded := b
	loaded.CPULoadAvgKnown, loaded.CPULoadAvg1, loaded.CPULoadAvg5, loaded.CPULoadAvg15 = true, 1.5, 2.25, 3
	onlyLoad := loaded
	onlyLoad.CPUTicksKnown = false
	for name, c := range map[string]struct {
		samples []hostwatch.Sample
		want    []string
	}{
		"nothing":    {nil, nil},
		"one sample": {[]hostwatch.Sample{a}, nil},
		"busy":       {[]hostwatch.Sample{a, b}, []string{"in use 25%"}},
		"both":       {[]hostwatch.Sample{a, loaded}, []string{"in use 25%", "load 1.50 2.25 3.00 · over 1, 5 and 15 min"}},
		"load":       {[]hostwatch.Sample{a, onlyLoad}, []string{"load 1.50 2.25 3.00 · over 1, 5 and 15 min"}},
	} {
		var got []string
		for _, row := range v.hostCPUWork(hostSnapshot{Samples: c.samples}, 70) {
			got = append(got, strings.Join(strings.Fields(StripANSI(row)), " "))
		}
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// What stands before the shown messages is said only at the first row.
func TestNoteAboutEarlierMessagesOnlyAtTheTop(t *testing.T) {
	var turns []vm.ThreadTurn
	for _, id := range []string{"t1", "t5", "t9", "t13", "t17"} {
		turns = append(turns, vm.ThreadTurn{ID: id, Prompt: "question " + id})
	}
	layout := console.ThreadView{Cols: 60, Rows: 6, Plain: true}.Layout(vm.Thread{Available: true, Turns: turns})
	top := layout.Scroll(console.ThreadScroll{}, -1000)
	middle := layout.Scroll(top, 3)
	if !layout.AtTop(top) || layout.AtTop(middle) {
		t.Fatal("the fixture has no top and middle")
	}
	for name, c := range map[string]struct {
		past   consolePast
		scroll console.ThreadScroll
		want   string
	}{
		"at the tail":         {consolePast{begins: conversationBegins}, console.ThreadScroll{}, ""},
		"at the top":          {consolePast{begins: conversationBegins}, top, conversationBegins},
		"between":             {consolePast{begins: conversationBegins}, middle, ""},
		"a note while moving": {consolePast{note: "Loading.", begins: conversationBegins}, middle, "Loading."},
		"more before it":      {consolePast{first: 9, more: true}, middle, "Page Up at the top loads earlier messages."},
		"nothing before it":   {consolePast{first: 1}, middle, ""},
		"no room for more":    {consolePast{first: 9, turns: make([]vm.ThreadTurn, consolePastTurns)}, middle, "No more earlier messages can be shown at once."},
	} {
		th := &consoleThread{layout: layout, scroll: c.scroll, past: c.past}
		if got := th.pastNote(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
