package app

import (
	"strings"
	"testing"
	"time"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

// While more text is coming, only whole words are stored, and a line that may
// become a secret of several words only when it is whole.
func TestStoredPartEndsWithAWholeWord(t *testing.T) {
	for text, want := range map[string]string{
		"":                             "",
		"one":                          "",
		"one ":                         "one ",
		"one two":                      "one ",
		"one\ttwo":                     "one\t",
		"one\ntwo":                     "one\n",
		"one two\nthree":               "one two\n",
		"one\r\ntwo":                   "one\r\n",
		"one two\r":                    "one ",
		"これは長い文です。次の":                  "これは長い文です。",
		"第一，第二、第":                      "第一，第二、",
		"これは":                          "",
		"first\nrun curl -u me:x y":    "first\n",
		"first\nSet-Cookie: a=b; c":    "first\n",
		"first\n-----BEGIN PRIVATE KE": "first\n",
		"curly hair is ":               "curly hair is ",
		"run curl x\nand then ":        "run curl x\nand then ",
	} {
		if got := text[:transcriptReady([]byte(text))]; got != want {
			t.Errorf("of %q the part %q is stored, want %q", text, got, want)
		}
	}
}

// An answer that is written for a long time makes a bounded number of parts, and
// its newest words never wait long.
func TestPartsOfALongAnswerStayFew(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	const step, words = 50 * time.Millisecond, 100 // 2 KB a second
	d := &transcriptDraft{}
	if d.text = append(d.text, "one "...); !d.due(now) {
		t.Fatal("the first words wait")
	}
	d.scanned, d.stored = len(d.text), now
	if d.due(now.Add(transcriptDraftPause - 1)) {
		t.Fatal("a second part goes out at once")
	}
	parts, longest, end := 0, time.Duration(0), 0
	for len(d.text) < transcriptTextBytes {
		now = now.Add(step)
		d.text = append(d.text, strings.Repeat("x", words)...)
		if !d.due(now) {
			continue
		}
		longest, end = max(longest, now.Sub(d.stored)), len(d.text)
		d.scanned, d.stored = len(d.text), now
		parts++
	}
	if parts < 20 || parts > 150 {
		t.Errorf("an answer of %d KB is stored in %d parts", transcriptTextBytes>>10, parts)
	}
	if limit := transcriptDraftPause*time.Duration(1+transcriptTextBytes>>13) + step; longest > limit || len(d.text)-end > transcriptTextBytes/8+words {
		t.Errorf("words waited %v, the last %d bytes are not stored", longest, len(d.text)-end)
	}
}

// Wherever a fragment is cut, inside a terminal control, a line end or a
// character, the parts add up to the text that a display shows.
func TestPartsAddUpWhereverAFragmentIsCut(t *testing.T) {
	const text = "one \x1b[1;31mred\x1b[0 q and\r\nこれは長い。次 the \x1b[2 K end of it "
	want := cleanTranscript(text)
	for size := 1; size <= len(text); size++ {
		s := newTranscriptTest(t)
		transcriptTurnState(t, s, 1, "a", TranscriptRunning)
		var got string
		add := func(records []SessionTranscriptRecord) {
			for _, r := range records {
				switch r.Event.Kind {
				case ct.EventTextDelta:
					got += r.Event.Text
				case ct.EventText:
					got = r.Event.Text
				}
			}
		}
		for rest := text; rest != ""; {
			n := min(size, len(rest))
			add(transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventTextDelta, MessageID: "m", Text: rest[:n]}))
			s.turns["a"].draft("m").stored = time.Time{} // as if the provider were slow
			rest = rest[n:]
		}
		add(transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventResult}))
		if got != want {
			t.Fatalf("in fragments of %d bytes: %q, want %q", size, got, want)
		}
	}
}
