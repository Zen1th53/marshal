package tui

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// Background messages on the Board. Anything the operator did not just ask
// for (a re-delivery to the Marshal, an egress alert, a recorded owner
// instruction, a verify result) is one Activity line, never the ANSWER
// overlay: the overlay covers the Board and is for the answer to the
// operator's own command. A click on the line shows the whole text.

// boardNote is one background message.
type boardNote struct {
	id   int
	At   time.Time
	Text string // the whole message, redacted
	Err  bool
}

// boardNotes is the Board's background messages, newest first.
type boardNotes struct {
	mu   sync.Mutex
	list []boardNote
	next int
	// folded is the same messages with repeats folded, for Board v2
	// Activity (boardv2_notefold.go).
	folded []foldedNote
}

// boardNoteLimit is how many background messages Activity remembers.
const boardNoteLimit = 16

// addNote records a background message for the Board's Activity and
// repaints. An empty message, or one repeating the newest, adds nothing.
func (w *Workspace) addNote(text string, isError bool) { w.addNoteAt(text, isError, time.Now()) }

// addNoteAt is addNote for a message that was recorded at an earlier time.
func (w *Workspace) addNoteAt(text string, isError bool, at time.Time) {
	text = strings.TrimSpace(stripMarkdownEmphasis(text))
	if text == "" {
		return
	}
	n := &w.notes
	n.mu.Lock()
	n.fold(text, isError, at)
	if len(n.list) > 0 && n.list[0].Text == text && n.list[0].Err == isError {
		n.mu.Unlock()
		return
	}
	n.next++
	i := 0
	for i < len(n.list) && n.list[i].At.After(at) {
		i++
	}
	n.list = slices.Insert(n.list, i, boardNote{id: n.next, At: at, Text: text, Err: isError})
	n.list = n.list[:min(len(n.list), boardNoteLimit)]
	n.mu.Unlock()
	w.requestRepaint()
}

// noteList is the background messages for a paint, newest first.
func (w *Workspace) noteList() []boardNote {
	w.notes.mu.Lock()
	defer w.notes.mu.Unlock()
	return append([]boardNote(nil), w.notes.list...)
}

// noteSeq is the monotonic count of recorded background notes.
func (w *Workspace) noteSeq() int {
	if w == nil {
		return 0
	}
	w.notes.mu.Lock()
	defer w.notes.mu.Unlock()
	return w.notes.next
}

// verifyActivityNote formats the consistent Activity note for any provider
// verification outcome, whether run from the Board card, Providers view,
// composer command, or Marshal proposal.
func verifyActivityNote(provider, text string, err error) (string, bool) {
	name := firstNonEmpty(canonicalNeutralProvider(provider), providerWorker(provider), strings.TrimSpace(provider))
	if err != nil {
		if name == "agy" && verifySignedOut(name, err) {
			// Not a broken harness: agy, which has no sign-in check of its
			// own, is not signed in (board v2 U4). Other providers' errors
			// already name a missing sign-in themselves.
			return notSignedInReason(name), true
		}
		return "Verify " + name + " failed: " + RedactContent(err.Error(), nil), true
	}
	return firstNonEmpty(strings.TrimSpace(text), "Verified "+name+"."), false
}

// recordVerifyNote writes a provider verification result to Activity and
// returns the formatted note text and error flag. Because addNote deduplicates
// identical consecutive notes, callers wrapping handleHarness never double-log.
func (w *Workspace) recordVerifyNote(provider, text string, err error) (string, bool) {
	msg, isErr := verifyActivityNote(provider, text, err)
	if w != nil {
		w.noteV2Verify(provider, err)
		if err == nil {
			w.engineChecked()
		}
		w.addNote(msg, isErr)
	}
	return msg, isErr
}

// openNote shows one background message whole in the ANSWER overlay: the
// operator clicked it, so it is their answer now.
func (w *Workspace) openNote(id int) bool {
	for _, n := range w.noteList() {
		if n.id == id {
			w.memoryAnswer(n.Text, n.Err)
			return true
		}
	}
	return false
}

// noteActivityBullets is how many "- " bullet lines of a worker's note follow
// its first line in Activity.
const noteActivityBullets = 3

// noteActivityText is a message's Activity text: its first line and, when the
// lines after it are "- " bullets, the first few of them, each on its own line
// (joined by "\n"; the Board paints one row each).
func noteActivityText(text string) string {
	shown, _ := noteActivityParts(text)
	return shown
}

// noteActivityParts is noteActivityText and what it leaves out of the message,
// which the logs show when the line is opened.
func noteActivityParts(text string) (shown, rest string) {
	first := noteSummary(text)
	if first == "" {
		return "", ""
	}
	out := []string{first}
	var left []string
	seen := false
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if !seen {
			seen = l != "" && cleanBoard(l) == first
			continue
		}
		b := strings.TrimSpace(cleanBoard(l))
		if b == "-" {
			continue
		}
		if !strings.HasPrefix(l, "- ") || len(out) > noteActivityBullets {
			left = append(left, l)
			continue
		}
		out = append(out, Truncate(b, 400))
		if VisibleLen(b) > 400 {
			left = append(left, l)
		}
	}
	return strings.Join(out, "\n"), activityRest(left)
}

// activityRestLimit bounds, in characters, what one Activity line carries for
// an opened log line; the Web's log shows no more of a field either.
const activityRestLimit = 4000

// activityRest is lines as the detail of an Activity line.
func activityRest(lines []string) string {
	var out []string
	for _, l := range lines {
		if l = strings.TrimSpace(cleanBoard(l)); l != "" {
			out = append(out, l)
		}
	}
	rest := []rune(strings.Join(out, "\n"))
	if len(rest) > activityRestLimit {
		return string(rest[:activityRestLimit]) + "…"
	}
	return string(rest)
}

// noteSummary is a message's one Activity line: its first non-empty line.
func noteSummary(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return cleanBoard(l)
		}
	}
	return ""
}
