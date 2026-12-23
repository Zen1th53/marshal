package hostlog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func saveTest(t *testing.T, s *Store, id string, notice bool) Receipt {
	t.Helper()
	r, err := s.SaveMessage(context.Background(), "s", Message{ID: id, Notice: notice, Text: Payload("text of " + id), Record: Payload("saved " + id)})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func moveTest(t *testing.T, s *Store, id string, states ...MessageState) (r Receipt) {
	t.Helper()
	for _, to := range states {
		change := MessageChange{To: to}
		if to == MessageSending {
			change.Generation = 1
		}
		var moved bool
		var err error
		if r, moved, err = s.MoveMessage(context.Background(), id, change); err != nil || !moved {
			t.Fatalf("%s to %s: moved %v, %v", id, to, moved, err)
		}
	}
	return r
}

func receiptTest(t *testing.T, s *Store, id string) Receipt {
	t.Helper()
	r, err := s.Receipt(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func kinds(records []Record) (kinds []string) {
	for _, r := range records {
		kinds = append(kinds, r.Turn+" "+r.Kind)
	}
	return kinds
}

func TestMessageGoesThroughItsStates(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	if _, err := s.Receipt(context.Background(), "m"); !errors.Is(err, ErrNoMessage) {
		t.Fatalf("a journal without messages: %v", err)
	}
	if open, err := s.OpenReceipts(context.Background(), "s"); err != nil || len(open) != 0 {
		t.Fatalf("a journal without messages: %v %v", open, err)
	}
	appendTest(t, s, "s", "something else")
	saved := saveTest(t, s, "m", false)
	if saved.State != MessageIntent || saved.FirstSeq != 2 || string(saved.Text) != "text of m" {
		t.Fatalf("saved %+v", saved)
	}
	moveTest(t, s, "m", MessageSending, MessageAcknowledged)
	done, moved, err := s.MoveMessage(context.Background(), "m", MessageChange{To: MessageCompleted, Failed: true, Record: Payload("why")})
	if err != nil || !moved || !done.Failed || done.Generation != 1 || done.LastSeq != 5 || len(done.Text) != 0 {
		t.Fatalf("completed %+v %v %v", done, moved, err)
	}
	closeTest(t, s)

	s = openTest(t, path, Options{})
	if got := receiptTest(t, s, "m"); fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", done) {
		t.Errorf("after a restart %+v, want %+v", got, done)
	}
	records := readAll(t, s, "s")
	want := []string{" test", "m message.intent", "m message.sending", "m message.acknowledged", "m message.completed"}
	if got := kinds(records); !slices.Equal(got, want) {
		t.Errorf("records %q", got)
	}
	if string(records[1].Payload) != "saved m" || string(records[4].Payload) != "why" || records[4].Generation != 1 {
		t.Errorf("the records do not carry what the caller gave")
	}
}

// Every pair of states: only the listed steps are possible, and a refused step
// writes nothing.
func TestOnlyListedStepsArePossible(t *testing.T) {
	ways := map[MessageState][]MessageState{
		MessageIntent:       {},
		MessageSending:      {MessageSending},
		MessageAcknowledged: {MessageSending, MessageAcknowledged},
		MessageCompleted:    {MessageSending, MessageCompleted},
		MessageRefused:      {MessageSending, MessageRefused},
		MessageWithdrawn:    {MessageWithdrawn},
		MessageUncertain:    {MessageSending, MessageUncertain},
		MessageArrived:      {MessageSending, MessageUncertain, MessageArrived},
	}
	allowed := map[MessageState][]MessageState{
		MessageIntent:       {MessageSending, MessageWithdrawn},
		MessageSending:      {MessageIntent, MessageAcknowledged, MessageCompleted, MessageRefused, MessageUncertain},
		MessageAcknowledged: {MessageCompleted, MessageUncertain},
		MessageUncertain:    {MessageArrived},
	}
	all := []MessageState{MessageInterrupted, MessageResent}
	for state := range ways {
		all = append(all, state)
	}
	for from, way := range ways {
		for _, to := range all {
			t.Run(string(from+" to "+to), func(t *testing.T) {
				s := openTest(t, testPath(t), Options{})
				saveTest(t, s, "m", false)
				moveTest(t, s, "m", way...)
				before := len(readAll(t, s, "s"))
				r, moved, err := s.MoveMessage(context.Background(), "m", MessageChange{To: to, Generation: 1})
				switch {
				case from == to:
					if err != nil || moved {
						t.Errorf("the same state again: %v %v", moved, err)
					}
				case slices.Contains(allowed[from], to):
					if err != nil || !moved || r.State != to {
						t.Errorf("got %s %v %v", r.State, moved, err)
					}
					return
				default:
					if !errors.Is(err, ErrMessageState) || moved || r.State != from {
						t.Errorf("got %s %v %v", r.State, moved, err)
					}
				}
				if after := len(readAll(t, s, "s")); after != before {
					t.Errorf("%d records became %d", before, after)
				}
			})
		}
	}
}

func TestSameMessageTwiceIsOneMessage(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	m := Message{ID: "m", Text: Payload("text of m"), Record: Payload("saved m")}
	saveTest(t, s, "m", false)
	for _, state := range []MessageState{MessageSending, MessageAcknowledged, MessageCompleted} {
		moveTest(t, s, "m", state)
		if r, err := s.SaveMessage(ctx, "s", m); err != nil || r.State != state {
			t.Fatalf("again while %s: %+v %v", state, r, err)
		}
	}
	other := m
	other.Text = Payload("canary-text")
	notice := m
	notice.Notice = true
	for name, try := range map[string]struct {
		session string
		message Message
	}{"other text": {"s", other}, "other sender": {"s", notice}, "other session": {"s2", m}} {
		_, err := s.SaveMessage(ctx, try.session, try.message)
		if !errors.Is(err, ErrMessageConflict) || strings.Contains(err.Error(), "canary") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := len(readAll(t, s, "s")); n != 4 {
		t.Errorf("%d records", n)
	}
	// The ID stays taken when its records are gone.
	if err := s.Cut(ctx, "s", 4, nil); err != nil {
		t.Fatal(err)
	}
	if r, err := s.SaveMessage(ctx, "s", m); err != nil || r.State != MessageCompleted {
		t.Errorf("after a cut: %+v %v", r, err)
	}
	if _, err := s.SaveMessage(ctx, "s", other); !errors.Is(err, ErrMessageConflict) {
		t.Errorf("other text after a cut: %v", err)
	}
}

// A message that came at a bad time keeps its text and its place.
func TestMessageGoesBackToWaiting(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	saveTest(t, s, "a", false)
	saveTest(t, s, "b", false)
	r := moveTest(t, s, "a", MessageSending, MessageIntent)
	if r.Generation != 0 || string(r.Text) != "text of a" {
		t.Errorf("%+v", r)
	}
	if _, lost, err := s.LoseMessage(context.Background(), "s", 9, nil); lost || err != nil {
		t.Errorf("a waiting message was lost: %v %v", lost, err)
	}
	open, err := s.OpenReceipts(context.Background(), "s")
	if err != nil || len(open) != 2 || open[0].ID != "a" {
		t.Errorf("open: %+v %v", open, err)
	}
	moveTest(t, s, "a", MessageSending, MessageAcknowledged, MessageCompleted)
}

func TestInvalidMessagesAreRefused(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	for name, m := range map[string]Message{
		"no ID":      {Text: Payload("x")},
		"ID":         {ID: "a b", Text: Payload("x")},
		"no text":    {ID: "a"},
		"long text":  {ID: "a", Text: make(Payload, MaxPayload+1)},
		"big record": {ID: "a", Text: Payload("x"), Record: make(Payload, MaxPayload+1)},
	} {
		if _, err := s.SaveMessage(ctx, "s", m); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	saveTest(t, s, "m", false)
	if _, _, err := s.MoveMessage(ctx, "m", MessageChange{To: MessageSending}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no process number: %v", err)
	}
	if _, _, err := s.MoveMessage(ctx, "none", MessageChange{To: MessageWithdrawn}); !errors.Is(err, ErrNoMessage) {
		t.Errorf("unknown message: %v", err)
	}
}

func TestOneMessageOfASessionIsUnderWay(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	for _, id := range []string{"a", "b"} {
		saveTest(t, s, id, false)
	}
	if _, err := s.SaveMessage(ctx, "s2", Message{ID: "elsewhere", Text: Payload("x")}); err != nil {
		t.Fatal(err)
	}
	send := MessageChange{To: MessageSending, Generation: 1}
	blocked := func(want error) {
		t.Helper()
		if r, moved, err := s.MoveMessage(ctx, "b", send); !errors.Is(err, want) || moved || r.State != MessageIntent {
			t.Errorf("got %s %v %v, want %v", r.State, moved, err, want)
		}
	}
	moveTest(t, s, "a", MessageSending)
	blocked(ErrMessageBusy)
	moveTest(t, s, "a", MessageAcknowledged)
	blocked(ErrMessageBusy)
	moveTest(t, s, "elsewhere", MessageSending)
	moveTest(t, s, "a", MessageUncertain)
	blocked(ErrMessageHeld)
	saveTest(t, s, "c", false) // writing goes on while the owner is asked
	moveTest(t, s, "a", MessageArrived)
	moveTest(t, s, "b", MessageSending)
}

func TestLostMessages(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	if _, lost, err := s.LoseMessage(ctx, "s", 9, nil); lost || err != nil {
		t.Fatalf("nothing to lose: %v %v", lost, err)
	}
	for _, id := range []string{"notice", "owner", "waiting"} {
		saveTest(t, s, id, id == "notice")
	}
	if r, _, err := s.MoveMessage(ctx, "waiting", MessageChange{To: MessageInterrupted}); !errors.Is(err, ErrMessageState) {
		t.Errorf("an owner message closed as interrupted: %+v %v", r, err)
	}
	moveTest(t, s, "notice", MessageSending, MessageAcknowledged)
	r, lost, err := s.LoseMessage(ctx, "s", 1, Payload("why"))
	if err != nil || !lost || r.ID != "notice" || r.State != MessageInterrupted || len(r.Text) != 0 {
		t.Fatalf("notice: %+v %v %v", r, lost, err)
	}
	// The notice holds nothing.
	if _, _, err := s.MoveMessage(ctx, "owner", MessageChange{To: MessageSending, Generation: 2}); err != nil {
		t.Fatal(err)
	}
	if _, lost, err := s.LoseMessage(ctx, "s", 1, nil); lost || err != nil {
		t.Fatalf("a message of a newer process: %v %v", lost, err)
	}
	r, lost, err = s.LoseMessage(ctx, "s", 1<<64-1, nil)
	if err != nil || !lost || r.ID != "owner" || r.State != MessageUncertain || string(r.Text) != "text of owner" {
		t.Fatalf("owner: %+v %v %v", r, lost, err)
	}
	if got := receiptTest(t, s, "waiting"); got.State != MessageIntent {
		t.Errorf("a message that was never sent became %s", got.State)
	}
	open, err := s.OpenReceipts(ctx, "s")
	if err != nil || len(open) != 2 || open[0].ID != "owner" || open[1].ID != "waiting" {
		t.Errorf("open: %+v %v", open, err)
	}
}

func TestSendingAgainIsANewMessage(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	saveTest(t, s, "taken", false)
	saveTest(t, s, "m", false)
	if _, err := s.RepeatMessage(ctx, "m", "new", nil); !errors.Is(err, ErrMessageState) {
		t.Errorf("a message that is not uncertain: %v", err)
	}
	moveTest(t, s, "m", MessageSending, MessageUncertain)
	for _, id := range []string{"m", "taken"} {
		if _, err := s.RepeatMessage(ctx, "m", id, nil); !errors.Is(err, ErrMessageConflict) {
			t.Errorf("sent again as %s: %v", id, err)
		}
	}
	if got := receiptTest(t, s, "m"); got.State != MessageUncertain {
		t.Fatalf("a refused repeat left %s", got.State)
	}
	for range 2 {
		r, err := s.RepeatMessage(ctx, "m", "new", Payload("again"))
		if err != nil || r.State != MessageIntent || r.Repeats != "m" || string(r.Text) != "text of m" {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if got := receiptTest(t, s, "m"); got.State != MessageResent || got.RepeatedBy != "new" || len(got.Text) != 0 {
		t.Errorf("the old message %+v", got)
	}
	if _, err := s.RepeatMessage(ctx, "m", "third", nil); !errors.Is(err, ErrMessageState) {
		t.Errorf("a second repeat: %v", err)
	}
	if _, _, err := s.MoveMessage(ctx, "m", MessageChange{To: MessageArrived}); !errors.Is(err, ErrMessageState) {
		t.Errorf("arrived after it was sent again: %v", err)
	}
	moveTest(t, s, "new", MessageSending)
}

// race runs both at once, many times, and wants exactly one to win.
func race(t *testing.T, prepare func(s *Store, id string), sides ...func(s *Store, id string) bool) {
	t.Helper()
	s := openTest(t, testPath(t), Options{})
	won := make([]int, len(sides))
	for round := range 40 {
		id := "m" + strconv.Itoa(round)
		prepare(s, id)
		start := make(chan struct{})
		wins := make([]bool, len(sides))
		var group sync.WaitGroup
		for i, side := range sides {
			group.Go(func() {
				<-start
				wins[i] = side(s, id)
			})
		}
		close(start)
		group.Wait()
		total := 0
		for i, win := range wins {
			if win {
				total++
				won[i]++
			}
		}
		if total != 1 {
			t.Fatalf("round %d: %d sides won", round, total)
		}
		// Leave nothing under way for the next round.
		if _, _, err := s.LoseMessage(context.Background(), "s", 1, nil); err != nil {
			t.Fatal(err)
		}
		if r := receiptTest(t, s, id); r.State == MessageUncertain {
			moveTest(t, s, id, MessageArrived)
		}
	}
	t.Logf("wins %v", won)
}

func moveSide(change MessageChange) func(*Store, string) bool {
	return func(s *Store, id string) bool {
		_, moved, err := s.MoveMessage(context.Background(), id, change)
		return moved && err == nil
	}
}

func TestOnlyOneSideWins(t *testing.T) {
	saved := func(s *Store, id string) { saveTest(t, s, id, false) }
	uncertain := func(s *Store, id string) {
		saveTest(t, s, id, false)
		moveTest(t, s, id, MessageSending, MessageUncertain)
	}
	send := moveSide(MessageChange{To: MessageSending, Generation: 1})
	t.Run("two senders", func(t *testing.T) { race(t, saved, send, send) })
	t.Run("send and withdraw", func(t *testing.T) { race(t, saved, send, moveSide(MessageChange{To: MessageWithdrawn})) })
	repeat := func(name string) func(*Store, string) bool {
		return func(s *Store, id string) bool {
			_, err := s.RepeatMessage(context.Background(), id, id+name, nil)
			return err == nil
		}
	}
	t.Run("two answers", func(t *testing.T) {
		race(t, uncertain, moveSide(MessageChange{To: MessageArrived}), repeat("-terminal"), repeat("-web"))
	})
}

// The text is needed until the message is closed, also when its records are
// gone. It never gets into a record, an error or a formatted receipt.
func TestTextStaysInTheOpenReceipt(t *testing.T) {
	const canary = "canary-2f7c1e"
	ctx := context.Background()
	path := testPath(t)
	s := openTest(t, path, Options{})
	if _, err := s.SaveMessage(ctx, "s", Message{ID: "m", Text: Payload(canary), Record: Payload("masked")}); err != nil {
		t.Fatal(err)
	}
	moveTest(t, s, "m", MessageSending, MessageUncertain)
	for _, r := range readAll(t, s, "s") {
		if strings.Contains(string(r.Payload), canary) {
			t.Errorf("record %d has the text", r.Seq)
		}
	}
	if err := s.Cut(ctx, "s", 3, nil); err != nil {
		t.Fatal(err)
	}
	r := receiptTest(t, s, "m")
	if string(r.Text) != canary {
		t.Fatal("the text was lost with the records")
	}
	_, _, err := s.MoveMessage(ctx, "m", MessageChange{To: MessageRefused})
	if err == nil || strings.Contains(fmt.Sprintf("%v %+v %#v", err, r, r), canary) {
		t.Errorf("the text can be seen: %v %+v", err, r)
	}
	moveTest(t, s, "m", MessageArrived)
	gone := func(when string) {
		t.Helper()
		for _, suffix := range []string{"", "-wal"} {
			content, err := os.ReadFile(path + suffix)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if strings.Contains(string(content), canary) {
				t.Errorf("%s: the closed message is still in the file %q", when, suffix)
			}
		}
	}
	gone("while the journal is open")
	closeTest(t, s) // the last close merges the write-ahead log
	gone("after the close")
}

func TestFullJournalSendsNothing(t *testing.T) {
	ctx := context.Background()
	path := testPath(t)
	s := openTest(t, path, Options{})
	saveTest(t, s, "m", false)
	closeTest(t, s)
	s = openTest(t, path, Options{MaxBytes: 1})
	if _, err := s.SaveMessage(ctx, "s", Message{ID: "big", Text: make(Payload, 50_000)}); !errors.Is(err, ErrFull) {
		t.Errorf("save: %v", err)
	}
	if _, err := s.Receipt(ctx, "big"); !errors.Is(err, ErrNoMessage) {
		t.Errorf("a refused save left a receipt: %v", err)
	}
	r, moved, err := s.MoveMessage(ctx, "m", MessageChange{To: MessageSending, Generation: 1, Record: make(Payload, 50_000)})
	if !errors.Is(err, ErrFull) || moved || r.State != MessageIntent {
		t.Errorf("claim: %s %v %v", r.State, moved, err)
	}
	if got := receiptTest(t, s, "m"); got.State != MessageIntent {
		t.Errorf("a refused claim left %s", got.State)
	}
}

// A commit that is not synced can be lost by a power cut after the message was
// sent. A kill cannot show that, so the setting itself is checked.
func TestCommitsAreSynced(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	var synchronous int
	if err := s.db.QueryRow("PRAGMA synchronous").Scan(&synchronous); err != nil || synchronous != 2 {
		t.Fatalf("synchronous is %d, want 2 (FULL): %v", synchronous, err)
	}
}

const receiptKillEnv = "MARSHAL_HOSTLOG_TEST_RECEIPT_KILL"

// messageScript takes one message through every kind of write.
func messageScript(s *Store) error {
	ctx := context.Background()
	_, err := s.SaveMessage(ctx, "s", Message{ID: "m", Text: Payload("text"), Record: Payload("saved")})
	for _, to := range []MessageState{MessageSending, MessageAcknowledged} {
		if err == nil {
			_, _, err = s.MoveMessage(ctx, "m", MessageChange{To: to, Generation: 1})
		}
	}
	if err == nil {
		_, _, err = s.LoseMessage(ctx, "s", 1, nil)
	}
	if err == nil {
		_, err = s.RepeatMessage(ctx, "m", "new", Payload("saved again"))
	}
	return err
}

// TestReceiptKillHelper is not a test of its own: it is the process that
// TestReceiptAndRecordSurviveTogether kills.
func TestReceiptKillHelper(t *testing.T) {
	args := strings.Split(os.Getenv(receiptKillEnv), "|")
	if len(args) != 3 {
		t.Skip("runs only as a helper")
	}
	count, _ := strconv.Atoi(args[2])
	s, err := Open(context.Background(), args[0], Options{Project: testProject, step: func(name string) {
		if name == args[1] {
			if count--; count == 0 {
				_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
				select {}
			}
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := messageScript(s); err != nil {
		t.Fatal(err)
	}
}

// A process is killed at every step of every kind of write. The receipts and
// the records must always tell the same story.
func TestReceiptAndRecordSurviveTogether(t *testing.T) {
	stories := map[string]string{
		"":              "",
		"m":             "intent",
		"m m":           "sending",
		"m m m":         "acknowledged",
		"m m m m":       "uncertain",
		"m m m m m new": "resent intent",
	}
	seen := map[string]bool{}
	for step, times := range map[string]int{
		"begin": 5, "insert record": 6, "move head": 6, "save receipt": 2, "move receipt": 4, "before commit": 5, "after commit": 5,
	} {
		for n := 1; n <= times; n++ {
			t.Run(fmt.Sprintf("%s %d", step, n), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), FileName)
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReceiptKillHelper$")
				cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%s|%s|%d", receiptKillEnv, path, step, n))
				if output, err := cmd.CombinedOutput(); !wasKilled(err) {
					t.Fatalf("the process was not killed: %v\n%s", err, output)
				}
				s := openTest(t, path, Options{})
				var turns, states []string
				last := map[string]Record{}
				for _, r := range readAll(t, s, "s") {
					turns = append(turns, r.Turn)
					last[r.Turn] = r
				}
				for _, id := range []string{"m", "new"} {
					r, err := s.Receipt(context.Background(), id)
					if errors.Is(err, ErrNoMessage) {
						continue
					}
					if err != nil {
						t.Fatal(err)
					}
					states = append(states, string(r.State))
					if last[id].Kind != MessageRecordKind(r.State) || last[id].Seq != r.LastSeq {
						t.Errorf("%s is %s at %d, its last record is %s at %d", id, r.State, r.LastSeq, last[id].Kind, last[id].Seq)
					}
				}
				story, known := stories[strings.Join(turns, " ")]
				if got := strings.Join(states, " "); !known || got != story {
					t.Errorf("records of %q with the receipts %q", turns, got)
				}
				seen[story] = true
			})
		}
	}
	for _, story := range stories {
		if !seen[story] {
			t.Errorf("no kill left %q", story)
		}
	}
}
