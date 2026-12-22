package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

func transcriptJournal(t *testing.T, path string, limit int64) *hostlog.Store {
	t.Helper()
	journal, err := hostlog.Open(t.Context(), path, hostlog.Options{Project: "p", MaxBytes: limit})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	return journal
}

func openTranscriptTest(t *testing.T, journal *hostlog.Store, secrets ...string) *SessionTranscript {
	t.Helper()
	s, err := OpenSessionTranscript(t.Context(), journal, "s", func() []string { return secrets })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newTranscriptTest(t *testing.T, secrets ...string) *SessionTranscript {
	t.Helper()
	return openTranscriptTest(t, transcriptJournal(t, filepath.Join(t.TempDir(), hostlog.FileName), 0), secrets...)
}

func transcriptOwner(id string) ct.Turn { return ct.Turn{ID: id, Text: "text of " + id, Owner: true} }

func transcriptTurnState(t *testing.T, s *SessionTranscript, generation uint64, id string, state TranscriptTurnState) {
	t.Helper()
	if _, err := s.RecordTurn(t.Context(), generation, transcriptOwner(id), state); err != nil {
		t.Fatal(err)
	}
}

func transcriptObserve(t *testing.T, s *SessionTranscript, generation uint64, e ct.Event) []SessionTranscriptRecord {
	t.Helper()
	records, err := s.Observe(t.Context(), ct.Observation{Generation: generation, Turn: ct.TurnID(e.TurnID), Event: &e})
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// transcriptOf reads the whole transcript and checks its numbers.
func transcriptOf(t *testing.T, journal *hostlog.Store) []SessionTranscriptRecord {
	t.Helper()
	var all []SessionTranscriptRecord
	cursor := hostlog.TranscriptCursor{Session: "s"}
	for {
		page, err := ReadSessionTranscript(t.Context(), journal, cursor, 3)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, page.Records...)
		if cursor = page.Next; cursor.Seq >= page.Head {
			break
		}
	}
	for i, r := range all {
		if r.Seq != uint64(i)+1 || r.Session != "s" {
			t.Fatalf("record %d is %s/%d", i+1, r.Session, r.Seq)
		}
	}
	return all
}

// transcriptTold is a short form of records for comparison.
func transcriptTold(records []SessionTranscriptRecord) []string {
	var out []string
	for _, r := range records {
		line := fmt.Sprintf("%s %s", r.Turn.ID, r.State)
		if r.State == "" {
			line = strings.TrimSpace(fmt.Sprintf("%s %s %s%s", r.Event.TurnID, r.Event.Kind, r.Event.Text, r.Event.ToolName))
			if r.Event.IsError {
				line += " failed"
			}
		}
		out = append(out, line)
	}
	return out
}

func wantTranscript(t *testing.T, records []SessionTranscriptRecord, want ...string) {
	t.Helper()
	if got := transcriptTold(records); !slices.Equal(got, want) {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// transcriptDrain records everything the fake provider has said so far.
func transcriptDrain(t *testing.T, s *SessionTranscript, d *sessiontest.Driver) {
	t.Helper()
	for {
		select {
		case o := <-d.Events():
			if _, err := s.Observe(t.Context(), o); err != nil {
				t.Fatal(err)
			}
		default:
			return
		}
	}
}

func TestSessionTranscriptKeepsItsNumbersAcrossARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), hostlog.FileName)
	journal := transcriptJournal(t, path, 0)
	hide := func() {
		t.Helper()
		if _, err := journal.Append(t.Context(), "s", hostlog.Entry{Kind: "outbox.intent", Payload: []byte("{}")}); err != nil {
			t.Fatal(err)
		}
	}
	provider := sessiontest.NewProvider(ct.Capabilities{Permissions: true, Resume: true})
	driver := provider.Driver(ct.DriverOptions{Generation: 1})
	defer driver.Close()
	if err := driver.Start(t.Context(), ct.Session{}); err != nil {
		t.Fatal(err)
	}
	s := openTranscriptTest(t, journal)
	transcriptDrain(t, s, driver)
	for _, id := range []string{"a", "b"} {
		hide()
		transcriptTurnState(t, s, 1, id, TranscriptQueued)
		hide()
		transcriptTurnState(t, s, 1, id, TranscriptRunning)
		if err := driver.Send(t.Context(), transcriptOwner(id), ct.Delivery{}); err != nil {
			t.Fatal(err)
		}
		driver.Say("answer to " + id)
		transcriptDrain(t, s, driver)
		hide()
		driver.Finish()
		transcriptDrain(t, s, driver)
	}
	before := transcriptOf(t, journal)
	var conversation []string
	for _, line := range transcriptTold(before) {
		if line != "session" {
			conversation = append(conversation, line)
		}
	}
	if want := []string{
		"a queued", "a running", "a text answer to a", "a result",
		"b queued", "b running", "b text answer to b", "b result",
	}; !slices.Equal(conversation, want) {
		t.Fatalf("got %q", conversation)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}

	journal = transcriptJournal(t, path, 0)
	s = openTranscriptTest(t, journal)
	if after := transcriptOf(t, journal); !reflect.DeepEqual(after, before) {
		t.Fatalf("after a restart\n%v\nwant\n%v", after, before)
	}
	hide()
	records, err := s.RecordTurn(t.Context(), 2, transcriptOwner("c"), TranscriptRunning)
	if err != nil || len(records) != 1 || records[0].Seq != uint64(len(before))+1 || records[0].Turn != transcriptOwner("c") {
		t.Fatalf("%+v %v", records, err)
	}
}

func TestPendingOutboxAloneMakesNoTurn(t *testing.T) {
	s := newTranscriptTest(t)
	if _, err := s.journal.Append(t.Context(), "s", hostlog.Entry{Kind: "outbox.intent", Turn: "a", Payload: []byte("text of a")}); err != nil {
		t.Fatal(err)
	}
	// Not even a provider that talks about the message makes it a turn.
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventText, MessageID: "m", Text: "x"})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventResult})
	notice := ct.Turn{ID: "n", Text: "a notice of Marshal"}
	if records, err := s.RecordTurn(t.Context(), 1, notice, TranscriptRunning); err != nil || records != nil {
		t.Fatalf("%v %v", records, err)
	}
	transcriptObserve(t, s, 1, ct.Event{TurnID: "n", Kind: ct.EventText, MessageID: "m", Text: "x"})
	if got := transcriptOf(t, s.journal); len(got) != 0 {
		t.Fatalf("displayed: %q", transcriptTold(got))
	}
	transcriptTurnState(t, s, 1, "a", TranscriptRunning)
	wantTranscript(t, transcriptOf(t, s.journal), "a running")
}

func TestTranscriptHidesWhatDoesNotFit(t *testing.T) {
	s := newTranscriptTest(t)
	transcriptTurnState(t, s, 1, "a", TranscriptRunning)
	transcriptTurnState(t, s, 1, "q", TranscriptQueued)
	for _, e := range []ct.Event{
		{TurnID: "a", Kind: ct.EventToolResult, ToolID: "never called"},
		{TurnID: "a", Kind: ct.EventToolUse, ToolID: "1", ToolName: "Read"},
		{TurnID: "a", Kind: ct.EventToolUse, ToolID: "1", ToolName: "Read twice"},
		{TurnID: "a", Kind: ct.EventToolResult, ToolID: "1", IsError: true},
		{TurnID: "a", Kind: ct.EventToolResult, ToolID: "1"},
		{TurnID: "a", Kind: ct.EventText, MessageID: "m"},
		{TurnID: "a", Kind: ct.EventText, Text: "without an ID"},
		{TurnID: "a", Kind: ct.EventText, MessageID: "m", Text: "diagnostic", IsError: true},
		{TurnID: "a", Kind: "new kind", Text: "x"},
		{TurnID: "q", Kind: ct.EventText, MessageID: "m", Text: "not running"},
		{TurnID: "z", Kind: ct.EventText, MessageID: "m", Text: "unknown turn"},
		{Kind: ct.EventExit}, // whose exit, while a turn runs?
		{Kind: ct.EventSession, SessionID: "native", Model: "model"},
		{TurnID: "a", Kind: ct.EventResult, IsError: true, Text: "diagnostic"},
		{TurnID: "a", Kind: ct.EventText, MessageID: "m", Text: "after the end"},
		{TurnID: "a", Kind: ct.EventExit},
		{Kind: ct.EventExit},
	} {
		transcriptObserve(t, s, 1, e)
	}
	if records, err := s.Observe(t.Context(), ct.Observation{Generation: 1, Turn: "a", Ask: &ct.PermissionAsk{ID: "ask"}}); err != nil || records != nil {
		t.Fatalf("a permission request: %v %v", records, err)
	}
	wantTranscript(t, transcriptOf(t, s.journal),
		"a running", "q queued", "a tool_use Read", "a tool_result failed", "a text without an ID",
		"a error", "session", "a result failed", "exit")

	transcriptTurnState(t, s, 1, "b", TranscriptRunning)
	for i := range transcriptTurnTools + 5 {
		id := fmt.Sprint(i)
		transcriptObserve(t, s, 1, ct.Event{TurnID: "b", Kind: ct.EventToolUse, ToolID: id, ToolName: "Read"})
		transcriptObserve(t, s, 1, ct.Event{TurnID: "b", Kind: ct.EventToolResult, ToolID: id})
	}
	if n := len(transcriptOf(t, s.journal)); n != 9+1+2*transcriptTurnTools {
		t.Fatalf("%d records after too many tool calls", n)
	}
}

func TestLateEventsOfAnOldProcessAreKeptButNotShown(t *testing.T) {
	s := newTranscriptTest(t)
	transcriptTurnState(t, s, 1, "a", TranscriptRunning)
	transcriptTurnState(t, s, 1, "a", TranscriptInterrupted)
	transcriptTurnState(t, s, 2, "b", TranscriptRunning)
	// The old process may even name the turn of the new one.
	transcriptObserve(t, s, 1, ct.Event{TurnID: "b", Kind: ct.EventText, MessageID: "m", Text: "late"})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "b", Kind: ct.EventTextDelta, MessageID: "m", Text: "late"})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "b", Kind: ct.EventResult})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventResult})
	transcriptObserve(t, s, 1, ct.Event{Kind: ct.EventSession})
	transcriptObserve(t, s, 2, ct.Event{TurnID: "b", Kind: ct.EventText, MessageID: "m", Text: "now"})
	transcriptObserve(t, s, 2, ct.Event{TurnID: "b", Kind: ct.EventResult})
	transcriptObserve(t, s, 1, ct.Event{Kind: ct.EventExit})
	wantTranscript(t, transcriptOf(t, s.journal), "a running", "a interrupted", "b running", "b text now", "b result")

	page, err := s.journal.Read(t.Context(), hostlog.Cursor{Session: "s"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	old := 0
	for _, r := range page.Records {
		if r.Generation == 1 {
			old++
		}
	}
	if old != 2+5 {
		t.Fatalf("the journal has %d records of the old process", old)
	}
}

func TestTranscriptTurnRules(t *testing.T) {
	s := newTranscriptTest(t)
	for _, turn := range []ct.Turn{
		{ID: "", Text: "x", Owner: true},
		{ID: "two words", Text: "x", Owner: true},
		{ID: strings.Repeat("x", transcriptIDBytes+1), Text: "x", Owner: true},
		{ID: "blank", Text: " \n\x1b[0m", Owner: true},
	} {
		if _, err := s.RecordTurn(t.Context(), 1, turn, TranscriptRunning); !errors.Is(err, ErrTranscriptTurn) {
			t.Errorf("turn %q: %v", turn.ID, err)
		}
	}
	states := []TranscriptTurnState{TranscriptQueued, TranscriptRunning, TranscriptRefused, TranscriptInterrupted}
	allowed := map[string]bool{
		"queued running": true, "queued refused": true, "queued interrupted": true, "running interrupted": true,
	}
	for _, from := range states {
		for _, to := range states {
			id := string(from + "-" + to)
			transcriptTurnState(t, s, 1, id, from)
			records, err := s.RecordTurn(t.Context(), 1, transcriptOwner(id), to)
			switch {
			case from == to:
				if err != nil || records != nil {
					t.Errorf("%s again: %v %v", from, records, err)
				}
			case allowed[string(from+" "+to)]:
				if err != nil || len(records) != 1 {
					t.Errorf("%s to %s: %v %v", from, to, records, err)
				}
			case !errors.Is(err, ErrTranscriptTurn):
				t.Errorf("%s to %s: %v", from, to, err)
			}
			other := transcriptOwner(id)
			other.Text = "another text"
			if _, err := s.RecordTurn(t.Context(), 1, other, to); !errors.Is(err, ErrTranscriptTurn) {
				t.Errorf("another text with the same ID: %v", err)
			}
		}
	}
	if _, err := s.RecordTurn(t.Context(), 1, transcriptOwner("x"), "uncertain"); !errors.Is(err, ErrTranscriptTurn) {
		t.Errorf("unknown state: %v", err)
	}

	s = newTranscriptTest(t)
	for i := range transcriptOpenTurns {
		transcriptTurnState(t, s, 1, fmt.Sprint(i), TranscriptQueued)
	}
	if _, err := s.RecordTurn(t.Context(), 1, transcriptOwner("more"), TranscriptQueued); !errors.Is(err, ErrTranscriptTurn) {
		t.Fatalf("too many open turns: %v", err)
	}
	transcriptTurnState(t, s, 1, "0", TranscriptInterrupted)
	transcriptTurnState(t, s, 1, "more", TranscriptQueued)
}

func TestTranscriptGathersStreamedText(t *testing.T) {
	s := newTranscriptTest(t)
	transcriptTurnState(t, s, 1, "a", TranscriptRunning)
	line := strings.Repeat("word ", 20) + "\n"
	stream := func(message string, lines int) (stored string) {
		for range lines {
			for _, part := range []string{line[:7], line[7:]} {
				for _, r := range transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventTextDelta, MessageID: message, Text: part}) {
					if r.Event.Kind != ct.EventTextDelta || r.Event.MessageID != message {
						t.Fatalf("%+v", r)
					}
					stored += r.Event.Text
				}
			}
		}
		return stored
	}
	if got := stream("m1", 100); !strings.HasPrefix(strings.Repeat(line, 100), got) || len(got) < 70*len(line) {
		t.Fatalf("%d bytes were stored while the message grew", len(got))
	}
	if n := len(transcriptOf(t, s.journal)); n > 30 {
		t.Fatalf("200 fragments made %d records", n)
	}
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventText, MessageID: "m1", Text: "final"})

	// The turn ends without the final text of the second message.
	stored := stream("m2", 30)
	short := stream("m3", 1)
	if short != "word " {
		t.Fatalf("the first words do not show at once: %q", short)
	}
	rest := transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventExit})
	if len(rest) != 3 || stored+rest[0].Event.Text != strings.Repeat(line, 30) || short+rest[1].Event.Text != line || rest[2].Event.Kind != ct.EventExit {
		t.Fatalf("the end of the turn: %q", transcriptTold(rest))
	}

	transcriptTurnState(t, s, 1, "b", TranscriptRunning)
	for range transcriptTextBytes/1000 + 10 {
		transcriptObserve(t, s, 1, ct.Event{TurnID: "b", Kind: ct.EventTextDelta, MessageID: "m", Text: strings.Repeat("ю", 500)})
	}
	rest, err := s.RecordTurn(t.Context(), 1, transcriptOwner("b"), TranscriptInterrupted)
	if err != nil || len(rest) != 2 || !rest[0].Shortened || len(rest[0].Event.Text) != transcriptTextBytes || rest[1].State != TranscriptInterrupted {
		t.Fatalf("a very long message: %d records, %v", len(rest), err)
	}
}

// Values that must not reach the journal, or not the transcript.
func TestTranscriptKeepsPrivateTextOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), hostlog.FileName)
	journal := transcriptJournal(t, path, 0)
	const known = "synthetic value"
	key := "ghp_" + strings.Repeat("Q7", 18)
	pem := "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("U1lOVEhFVElD", 5) + "\n" + "c2hvcnQ=\n-----END PRIVATE KEY-----\n"
	s := openTranscriptTest(t, journal, known)

	turn := ct.Turn{ID: "a", Text: "use " + known + " and " + key[:10] + "\x1b[0m" + key[10:], Owner: true}
	if _, err := s.RecordTurn(t.Context(), 1, turn, TranscriptRunning); err != nil {
		t.Fatal(err)
	}
	filler := strings.Repeat("some plain text\n", 80)
	secret := filler + "it is " + known + "\n" + "password=hunter2-hunter2\n" + pem + key + "\n" + filler
	split := func(message, text string) {
		for len(text) > 0 {
			n := min(7, len(text))
			transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventTextDelta, MessageID: message, Text: text[:n]})
			s.turns["a"].draft(message).stored = time.Time{} // as if the provider were slow
			text = text[n:]
		}
	}
	split("m1", secret)
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventText, MessageID: "m1", Text: secret})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventToolUse, MessageID: "m1", ToolID: "1", ToolName: "Bash", ToolInput: "PRIVATE-INPUT",
		EventRecord: ct.EventRecord{Detail: "deploy --note plain " + strings.Repeat("a", transcriptDetailBytes-40) + " " + key}})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventToolResult, ToolID: "1", Text: "PRIVATE-OUTPUT",
		// The cut would leave the end of the key, which looks like nothing.
		EventRecord: ct.OutputRecord(secret + key + strings.Repeat("o", transcriptOutputBytes-10))})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventError, Text: "tries again with " + key, EventRecord: ct.EventRecord{Note: ct.NoteRetry}})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventError, Text: "PRIVATE-DIAGNOSTIC", IsError: true})
	cost := 0.5
	transcriptObserve(t, s, 1, ct.Event{Kind: ct.EventSession, SessionID: "PRIVATE-SESSION", Model: "model-" + known})
	split("m2", secret) // without a final text
	// Inside a line that never ends, each time in another place of a word.
	for i, private := range []string{known, "password=hunter2-hunter2", key, "curl -u \"me:hunter2 hunter2\" x", "Bearer " + key} {
		for lead := range 7 {
			message, text := fmt.Sprint("line-", i, "-", lead), "The words "+strings.Repeat("a", lead)+" go on, "+private+" and so on"
			split(message, text)
			transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventText, MessageID: message, Text: text})
		}
	}
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventResult, Text: "PRIVATE-RESULT", SessionID: "PRIVATE-SESSION", CostUSD: &cost})
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventText, MessageID: "m3", Text: "late " + key})
	transcriptObserve(t, s, 1, ct.Event{Kind: ct.EventExit, Text: "PRIVATE-EXIT"})

	// Put the messages together as a display does.
	messages := map[string]string{}
	for _, r := range transcriptOf(t, journal) {
		switch r.Event.Kind {
		case ct.EventTextDelta:
			messages[r.Event.MessageID] += r.Event.Text
		case ct.EventText:
			messages[r.Event.MessageID] = r.Event.Text
		}
	}
	for _, id := range []string{"m1", "m2"} {
		if text := messages[id]; !strings.HasPrefix(text, filler) || !strings.HasSuffix(text, filler) || len(text) <= 2*len(filler) {
			t.Errorf("message %s lost plain text: %q", id, text)
		}
	}
	if len(messages) != 2+5*7 {
		t.Errorf("%d messages are displayed", len(messages))
	}
	for _, suffix := range []string{"", "-wal"} {
		content, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{known, key, key[:16], key[10:], "hunter2", "U1lOVEhFVElD", "c2hvcnQ", "PRIVATE-"} {
			if strings.Contains(string(content), private) {
				t.Errorf("the journal%s holds %q", suffix, private)
			}
		}
	}
}

func TestTranscriptGoesOnInsideATurnAfterARestart(t *testing.T) {
	s := newTranscriptTest(t)
	transcriptTurnState(t, s, 1, "done", TranscriptRunning)
	transcriptObserve(t, s, 1, ct.Event{TurnID: "done", Kind: ct.EventResult})
	transcriptTurnState(t, s, 1, "a", TranscriptRunning)
	transcriptTurnState(t, s, 1, "q", TranscriptQueued)
	transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventToolUse, ToolID: "1", ToolName: "Read"})
	long := strings.Repeat("a line of text\n", 200)
	if got := transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventTextDelta, MessageID: "m", Text: long}); len(got) != 1 {
		t.Fatalf("%q", transcriptTold(got))
	}

	s = openTranscriptTest(t, s.journal)
	if _, err := s.RecordTurn(t.Context(), 2, transcriptOwner("done"), TranscriptRunning); !errors.Is(err, ErrTranscriptTurn) {
		t.Fatalf("a finished turn ran again: %v", err)
	}
	// The beginning of the message is gone, so a fragment would not fit.
	if got := transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventTextDelta, MessageID: "m", Text: long}); len(got) != 0 {
		t.Fatalf("%q", transcriptTold(got))
	}
	wantTranscript(t, transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventToolResult, ToolID: "1"}), "a tool_result")
	wantTranscript(t, transcriptObserve(t, s, 1, ct.Event{TurnID: "a", Kind: ct.EventText, MessageID: "m", Text: "final"}), "a text final")
	transcriptTurnState(t, s, 2, "a", TranscriptInterrupted)
	transcriptTurnState(t, s, 2, "q", TranscriptRunning)
	wantTranscript(t, transcriptObserve(t, s, 2, ct.Event{TurnID: "q", Kind: ct.EventResult}), "q result")
}

func TestTranscriptTurnRepeatsItsFirstText(t *testing.T) {
	var secrets []string
	journal := transcriptJournal(t, filepath.Join(t.TempDir(), hostlog.FileName), 0)
	s, err := OpenSessionTranscript(t.Context(), journal, "s", func() []string { return secrets })
	if err != nil {
		t.Fatal(err)
	}
	transcriptTurnState(t, s, 1, "a", TranscriptQueued)
	secrets = []string{"text of a"} // known only now
	transcriptTurnState(t, s, 1, "a", TranscriptRunning)
	got := transcriptOf(t, journal)
	if len(got) != 2 || got[0].Turn != got[1].Turn {
		t.Fatalf("%+v", got)
	}
}

func TestFailedTranscriptAppendCanBeRepeated(t *testing.T) {
	s := newTranscriptTest(t)
	transcriptTurnState(t, s, 1, "a", TranscriptRunning)
	long := strings.Repeat("a line of text\n", 200)
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	for _, e := range []ct.Event{
		{TurnID: "a", Kind: ct.EventTextDelta, MessageID: "m", Text: long},
		{TurnID: "a", Kind: ct.EventToolUse, ToolID: "1", ToolName: "Read"},
		{TurnID: "a", Kind: ct.EventToolResult, ToolID: "1"},
		{TurnID: "a", Kind: ct.EventResult},
	} {
		if _, err := s.Observe(stopped, ct.Observation{Generation: 1, Turn: "a", Event: &e}); err == nil {
			t.Fatalf("%s was stored", e.Kind)
		}
		if got := transcriptObserve(t, s, 1, e); len(got) != 1 {
			t.Fatalf("%s again: %q", e.Kind, transcriptTold(got))
		}
	}
	if _, err := s.RecordTurn(stopped, 1, transcriptOwner("b"), TranscriptRunning); err == nil {
		t.Fatal("a turn was stored")
	}
	transcriptTurnState(t, s, 1, "b", TranscriptRunning)
	if got := transcriptOf(t, s.journal); len(got) != 6 || got[1].Event.Text != long {
		t.Fatalf("%q", transcriptTold(got))
	}
}

func TestRemovedHistoryIsNotContinued(t *testing.T) {
	s := newTranscriptTest(t)
	transcriptTurnState(t, s, 1, "a", TranscriptInterrupted)
	if err := s.journal.Cut(t.Context(), "s", 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSessionTranscript(t.Context(), s.journal, "s", nil); !errors.Is(err, ErrTranscriptCut) {
		t.Fatalf("got %v", err)
	}
}
