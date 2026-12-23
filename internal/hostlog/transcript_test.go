package hostlog

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func shown(payload string) TranscriptEntry {
	return TranscriptEntry{Entry: entry(payload), Shown: true}
}
func hidden(payload string) TranscriptEntry {
	return TranscriptEntry{Entry: entry(payload)}
}

func showTest(t *testing.T, s *Store, session string, entries ...TranscriptEntry) []TranscriptRecord {
	t.Helper()
	records, err := s.AppendTranscript(context.Background(), session, entries...)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// readShown follows the pages of a transcript from the beginning.
func readShown(t *testing.T, s *Store, session string, limit int) []TranscriptRecord {
	t.Helper()
	var all []TranscriptRecord
	cursor := TranscriptCursor{Session: session}
	for {
		page, err := s.ReadTranscript(context.Background(), cursor, limit)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, page.Records...)
		if cursor = page.Next; cursor.Seq >= page.Head {
			break
		}
	}
	for i, r := range all {
		if r.TranscriptSeq != uint64(i)+1 {
			t.Fatalf("displayed record %d has number %d", i+1, r.TranscriptSeq)
		}
	}
	return all
}

// places lists "number>journal number payload" of each record.
func places(records []TranscriptRecord) []string {
	var out []string
	for _, r := range records {
		out = append(out, fmt.Sprintf("%d>%d %s", r.TranscriptSeq, r.Seq, []byte(r.Payload)))
	}
	return out
}

func TestTranscriptNumbersOnlyWhatIsShown(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	appendTest(t, s, "s", "receipt")
	got := showTest(t, s, "s", hidden("x"), shown("a"), hidden("x"), shown("b"))
	if want := []string{"0>2 x", "1>3 a", "0>4 x", "2>5 b"}; !slices.Equal(places(got), want) {
		t.Fatalf("appended %v, want %v", places(got), want)
	}
	appendTest(t, s, "s", "receipt", "receipt")
	showTest(t, s, "other", shown("o"))
	showTest(t, s, "s", shown("c"))

	before := readShown(t, s, "s", 100)
	if want := []string{"1>3 a", "2>5 b", "3>8 c"}; !slices.Equal(places(before), want) {
		t.Fatalf("transcript %v, want %v", places(before), want)
	}
	if got := places(readShown(t, s, "other", 100)); !slices.Equal(got, []string{"1>1 o"}) {
		t.Fatalf("another session: %v", got)
	}
	if n := len(readAll(t, s, "s")); n != 8 {
		t.Fatalf("the journal holds %d records", n)
	}
	closeTest(t, s)

	s = openTest(t, path, Options{})
	if after := readShown(t, s, "s", 1); !reflect.DeepEqual(after, before) {
		t.Fatalf("after a restart %v, want %v", after, before)
	}
	if got := showTest(t, s, "s", shown("d")); got[0].TranscriptSeq != 4 || got[0].Seq != 9 {
		t.Fatalf("numbering went on at %v", places(got))
	}
}

func TestTranscriptWithNothingShown(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	if _, err := s.ReadTranscript(context.Background(), TranscriptCursor{Session: "s"}, 1); !errors.Is(err, ErrNoSession) {
		t.Fatalf("unknown session: %v", err)
	}
	appendTest(t, s, "s", "receipt")
	showTest(t, s, "s", hidden("x"))
	for range 2 { // without and with the index
		page, err := s.ReadTranscript(context.Background(), TranscriptCursor{Session: "s"}, 1)
		if err != nil || page.Head != 0 || page.Next.Seq != 0 || len(page.Records) != 0 {
			t.Fatalf("%+v %v", page, err)
		}
		showTest(t, s, "other", shown("o"))
	}
	for _, limit := range []int{-1, 0, maxPage + 1} {
		if _, err := s.ReadTranscript(context.Background(), TranscriptCursor{Session: "s"}, limit); !errors.Is(err, ErrInvalid) {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}

func TestTranscriptCursorAnswers(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	old := s.HostEpoch()
	for _, session := range []string{"whole", "cut", "gone"} {
		showTest(t, s, session, hidden("x"), shown("a"), hidden("x"), shown("b"), hidden("x"), shown("c"))
	}
	closeTest(t, s)
	s = openTest(t, path, Options{})
	now := s.HostEpoch()
	// Through record 5, so 1 and 2 of the transcript are gone.
	if err := s.Cut(context.Background(), "cut", 5, Payload("sum")); err != nil {
		t.Fatal(err)
	}
	if err := s.Cut(context.Background(), "gone", 6, nil); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		cursor   TranscriptCursor
		reset    Reset
		snapshot string // "-" means none
		cut      uint64
		records  []string
	}{
		"new reader":              {TranscriptCursor{"whole", "", 0}, ResetEpoch, "-", 0, []string{"1>2 a", "2>4 b", "3>6 c"}},
		"same epoch, behind":      {TranscriptCursor{"whole", now, 1}, ResetNone, "-", 0, []string{"2>4 b", "3>6 c"}},
		"same epoch, up to date":  {TranscriptCursor{"whole", now, 3}, ResetNone, "-", 0, nil},
		"old epoch, up to date":   {TranscriptCursor{"whole", old, 3}, ResetEpoch, "-", 0, []string{"1>2 a", "2>4 b", "3>6 c"}},
		"ahead":                   {TranscriptCursor{"whole", now, 4}, ResetAhead, "-", 0, []string{"1>2 a", "2>4 b", "3>6 c"}},
		"new reader, cut":         {TranscriptCursor{"cut", "", 0}, ResetEpoch, "sum", 2, []string{"3>6 c"}},
		"same epoch, removed":     {TranscriptCursor{"cut", now, 1}, ResetCut, "sum", 2, []string{"3>6 c"}},
		"same epoch, at the cut":  {TranscriptCursor{"cut", now, 2}, ResetNone, "-", 2, []string{"3>6 c"}},
		"everything removed":      {TranscriptCursor{"gone", "", 0}, ResetEpoch, "", 3, nil},
		"at the end, all removed": {TranscriptCursor{"gone", now, 3}, ResetNone, "-", 3, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := s.ReadTranscript(context.Background(), c.cursor, 100)
			if err != nil {
				t.Fatal(err)
			}
			if got.Reset != c.reset || got.CutThrough != c.cut || !slices.Equal(places(got.Records), c.records) {
				t.Errorf("reset %q cut %d records %v", got.Reset, got.CutThrough, places(got.Records))
			}
			if (got.Snapshot == nil) != (c.snapshot == "-") || got.Snapshot != nil && string(got.Snapshot) != c.snapshot {
				t.Errorf("snapshot %q, want %q", []byte(got.Snapshot), c.snapshot)
			}
			if want := (TranscriptCursor{c.cursor.Session, now, 3}); got.Next != want || got.Head != 3 {
				t.Errorf("next %+v head %d", got.Next, got.Head)
			}
		})
	}
	if got := showTest(t, s, "gone", shown("d")); got[0].TranscriptSeq != 4 {
		t.Errorf("numbering restarted at %d after a cut", got[0].TranscriptSeq)
	}
}

func TestTranscriptPagesAreBounded(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	for range 6 {
		showTest(t, s, "s", hidden("x"), shown(strings.Repeat("x", MaxPayload)))
	}
	page, err := s.ReadTranscript(context.Background(), TranscriptCursor{Session: "s"}, maxPage)
	if err != nil || len(page.Records) != maxPageBytes/MaxPayload || page.Head != 6 {
		t.Fatalf("%d records, head %d, %v", len(page.Records), page.Head, err)
	}
	if n := len(readShown(t, s, "s", maxPage)); n != 6 {
		t.Fatalf("the pages hold %d records", n)
	}
}

// At every step of an append the files are copied as a killed host would leave
// them. A copy holds the batch and its places, or neither.
func TestTranscriptIsWrittenWithItsRecords(t *testing.T) {
	path := testPath(t)
	copies := map[string]string{}
	watch := false
	s := openTest(t, path, Options{step: func(name string) {
		if watch {
			copies[fmt.Sprintf("%02d %s", len(copies), name)] = copyJournal(t, path)
		}
	}})
	showTest(t, s, "s", shown("a"), hidden("x"))
	watch = true
	showTest(t, s, "s", hidden("x"), shown("b"), shown("c"))
	watch = false
	if len(copies) != 9 {
		t.Fatalf("the append passed %d steps", len(copies))
	}
	for step, target := range copies {
		killed := openTest(t, target, Options{})
		journal, transcript := len(readAll(t, killed, "s")), len(readShown(t, killed, "s", 10))
		want := [2]int{2, 1}
		if strings.HasSuffix(step, "after commit") {
			want = [2]int{5, 3}
		}
		if got := [2]int{journal, transcript}; got != want {
			t.Errorf("killed at %q: %v records and displayed ones, want %v", step, got, want)
		}
		if got := showTest(t, killed, "s", shown("next")); got[0].TranscriptSeq != uint64(want[1])+1 {
			t.Errorf("killed at %q: numbering went on at %d", step, got[0].TranscriptSeq)
		}
	}
}

func TestRefusedTranscriptAppendUsesNoNumber(t *testing.T) {
	s := openTest(t, testPath(t), Options{MaxBytes: 256 << 10})
	showTest(t, s, "s", shown("a"))
	if _, err := s.AppendTranscript(context.Background(), "s", shown(strings.Repeat("x", 512<<10))); !errors.Is(err, ErrFull) {
		t.Fatalf("over the size limit: %v", err)
	}
	if _, err := s.AppendTranscript(context.Background(), "s"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nothing to append: %v", err)
	}
	showTest(t, s, "s", shown("b"))
	if got := places(readShown(t, s, "s", 10)); !slices.Equal(got, []string{"1>1 a", "2>2 b"}) {
		t.Fatalf("%v", got)
	}
}

func TestConcurrentTranscriptAppendsLeaveNoHole(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 10 {
				if _, err := s.AppendTranscript(context.Background(), "s", hidden("x"), shown("a")); err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
	records := readShown(t, s, "s", 7)
	if len(records) != 40 {
		t.Fatalf("%d records", len(records))
	}
	for i := 1; i < len(records); i++ {
		if records[i].Seq <= records[i-1].Seq {
			t.Fatal("the transcript is not in the order of the journal")
		}
	}
}

func TestMissingShownRecordIsReported(t *testing.T) {
	for name, damage := range map[string]string{
		"record": "DELETE FROM records WHERE seq = 2",
		"place":  "DELETE FROM transcript WHERE seq = 2",
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t, testPath(t), Options{})
			showTest(t, s, "s", shown("a"), shown("b"), shown("c"))
			if _, err := s.db.Exec(damage); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ReadTranscript(context.Background(), TranscriptCursor{Session: "s"}, 10); !errors.Is(err, ErrDamaged) {
				t.Fatalf("got %v", err)
			}
		})
	}
}
