package engines

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// A reply of Codex that stood still in its last table row, and the message that it wrote
// five minutes later instead.
const (
	cutOff = "Marshal lists three earlier jobs, all by Codex 6.3 Astra.\n\n| Job | Changes | Outcome |\n|---|---|---|\n" +
		"| Oldest | 3 files, +20 −11 | Continued in the newest job |\n| Second | 3 files, +7 −5 | Merged into main |\n| Newest | 5 files, +39 −19 | Merged into main"
	whole = "Marshal lists three earlier jobs, all performed by Codex 6.3 Astra.\n\n| Job | Changes | Outcome |\n|---|---|---|\n" +
		"| Oldest | 3 files, +20 −11 | Continued in the newest job |\n| Middle | 3 files, +7 −5 | Merged into main |\n| Newest | 5 files, +39 −19 | Merged into main |\n\n" +
		"**The original orders and reports are unavailable.** Marshal has withheld their text because something was previously forgotten. None has a recorded review.\n\nI used only Marshal, as requested."
	begins = "I’ll check Marshal’s worker history for the original orders and reports."
)

// pieces sends a message as an engine streams it.
func (f *fake) pieces(id, text string) {
	for _, piece := range strings.SplitAfter(text, " ") {
		f.text("agent_message_chunk", id, piece)
	}
}

// read is the answer as a window puts it together.
func read(t *testing.T, h *Head, s Session, m Message) string {
	t.Helper()
	answer := ""
	for e := range h.Send(t.Context(), s, m) {
		switch e.Kind {
		case KindText:
			answer += e.Text
		case KindAnew:
			if e.Anew == "" || !strings.HasSuffix(answer, e.Anew) {
				t.Errorf("it is not the end of the answer: %q", e.Anew)
			}
			answer = strings.TrimSuffix(answer, e.Anew)
		}
	}
	return answer
}

// Codex tries again without a word when nothing has come for five minutes.
func TestAMessageWrittenAnewIsReadOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
			f.pieces("m1", begins)
			f.update("tool_call", object{"toolCallId": "c1", "title": "Read the result", "status": "completed"})
			f.pieces("m2", cutOff)
			time.Sleep(5*time.Minute + 3*time.Second)
			f.pieces("m3", whole)
			return object{"stopReason": "end_turn"}
		})
		if got, want := read(t, h, start(t, h, "codex"), Message{Text: "Go.", Anew: true}), begins+"\n\n"+whole; got != want {
			t.Errorf("the answer is:\n%s", got)
		}
	})
}

// Only a message that surely was given up is taken away.
func TestWhatCountsAsWrittenAnew(t *testing.T) {
	const wait = 5*time.Minute + time.Second
	used := func(f *fake, n int) { f.update("usage_update", object{"used": n, "size": 200000}) }
	retries := func(f *fake) {
		f.update("session_info_update", object{"_meta": object{"codex": object{"error": object{"message": "Reconnecting... 2/5", "willRetry": true}}}})
	}
	both := cutOff + "\n\n" + whole
	for name, c := range map[string]struct {
		play func(f *fake)
		keep bool // the caller does not know of texts that are taken back
		want string
	}{
		"the first message of the answer": {play: func(f *fake) { f.pieces("m1", cutOff); time.Sleep(wait); f.pieces("m2", whole) }, want: whole},
		"given up twice": {play: func(f *fake) {
			f.pieces("m1", cutOff)
			time.Sleep(wait)
			f.pieces("m2", "Marshal lists three")
			retries(f)
			f.pieces("m3", whole)
		}, want: whole},
		"Codex says that it tries again": {play: func(f *fake) { f.pieces("m1", cutOff); retries(f); f.pieces("m2", whole) }, want: whole},
		"the old figures are told once more": {play: func(f *fake) {
			used(f, 1200)
			f.pieces("m1", cutOff)
			time.Sleep(wait)
			used(f, 1200)
			f.pieces("m2", whole)
		}, want: whole},
		"it thinks again first": {play: func(f *fake) {
			f.pieces("m1", cutOff)
			time.Sleep(wait)
			f.text("agent_thought_chunk", "t2", "Let me see.")
			f.pieces("m2", whole)
		}, want: whole},

		"a caller that does not ask": {play: func(f *fake) { f.pieces("m1", cutOff); time.Sleep(wait); f.pieces("m2", whole) }, keep: true, want: both},
		"no silence":                 {play: func(f *fake) { f.pieces("m1", cutOff); time.Sleep(time.Minute); f.pieces("m2", whole) }, want: both},
		"the same message goes on":   {play: func(f *fake) { f.pieces("m1", cutOff); time.Sleep(wait); f.pieces("m1", " |") }, want: cutOff + " |"},
		"a whole sentence":           {play: func(f *fake) { f.pieces("m1", begins); time.Sleep(wait); f.pieces("m2", whole) }, want: begins + "\n\n" + whole},
		"the message was counted": {play: func(f *fake) {
			used(f, 1200)
			f.pieces("m1", cutOff)
			used(f, 1300)
			time.Sleep(wait)
			f.pieces("m2", whole)
		}, want: both},
		"a step between": {play: func(f *fake) {
			f.pieces("m1", cutOff)
			f.update("tool_call", object{"toolCallId": "c1", "title": "Read", "status": "completed"})
			time.Sleep(wait)
			f.pieces("m2", whole)
		}, want: both},
		"a thought between": {play: func(f *fake) {
			f.pieces("m1", cutOff)
			f.text("agent_thought_chunk", "t1", "Let me see.")
			time.Sleep(wait)
			f.pieces("m2", whole)
		}, want: both},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
					c.play(f)
					return object{"stopReason": "end_turn"}
				})
				if got := read(t, h, start(t, h, "codex"), Message{Text: "Go.", Anew: !c.keep}); got != c.want {
					t.Errorf("the answer is:\n%s", got)
				}
			})
		})
	}
}
