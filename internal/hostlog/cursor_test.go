package hostlog

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
)

func seqs(records []Record) (first, last uint64) {
	if len(records) == 0 {
		return 0, 0
	}
	return records[0].Seq, records[len(records)-1].Seq
}

func TestCursorAnswers(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	appendTest(t, s, "whole", "1", "2", "3")
	appendTest(t, s, "cut", "1", "2", "3", "4", "5")
	appendTest(t, s, "gone", "1", "2")
	oldEpoch := s.HostEpoch()
	closeTest(t, s)
	s = openTest(t, path, Options{})
	if err := s.Cut(context.Background(), "cut", 3, Payload("sum 1-3")); err != nil {
		t.Fatal(err)
	}
	if err := s.Cut(context.Background(), "gone", 2, nil); err != nil {
		t.Fatal(err)
	}
	now := s.HostEpoch()
	for name, c := range map[string]struct {
		cursor      Cursor
		reset       Reset
		snapshot    string // "-" means none
		cut         uint64
		first, last uint64
		next        uint64
	}{
		"new reader, whole log":       {Cursor{"whole", "", 0}, ResetEpoch, "-", 0, 1, 3, 3},
		"same epoch, behind":          {Cursor{"whole", now, 1}, ResetNone, "-", 0, 2, 3, 3},
		"same epoch, up to date":      {Cursor{"whole", now, 3}, ResetNone, "-", 0, 0, 0, 3},
		"old epoch, up to date":       {Cursor{"whole", oldEpoch, 3}, ResetEpoch, "-", 0, 1, 3, 3},
		"ahead":                       {Cursor{"whole", now, 4}, ResetAhead, "-", 0, 1, 3, 3},
		"far ahead":                   {Cursor{"whole", now, math.MaxUint64}, ResetAhead, "-", 0, 1, 3, 3},
		"new reader, cut log":         {Cursor{"cut", "", 0}, ResetEpoch, "sum 1-3", 3, 4, 5, 5},
		"old epoch, cut log":          {Cursor{"cut", oldEpoch, 5}, ResetEpoch, "sum 1-3", 3, 4, 5, 5},
		"same epoch, removed records": {Cursor{"cut", now, 2}, ResetCut, "sum 1-3", 3, 4, 5, 5},
		"same epoch, at the cut":      {Cursor{"cut", now, 3}, ResetNone, "-", 3, 4, 5, 5},
		"everything removed":          {Cursor{"gone", "", 0}, ResetEpoch, "", 2, 0, 0, 2},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := s.Read(context.Background(), c.cursor, 100)
			if err != nil {
				t.Fatal(err)
			}
			first, last := seqs(got.Records)
			if got.Reset != c.reset || got.CutThrough != c.cut || first != c.first || last != c.last {
				t.Errorf("reset %q cut %d records %d-%d", got.Reset, got.CutThrough, first, last)
			}
			if (got.Snapshot == nil) != (c.snapshot == "-") || got.Snapshot != nil && string(got.Snapshot) != c.snapshot {
				t.Errorf("snapshot %q (nil %v), want %q", []byte(got.Snapshot), got.Snapshot == nil, c.snapshot)
			}
			if want := (Cursor{c.cursor.Session, now, c.next}); got.Next != want || got.Head != c.next {
				t.Errorf("next %+v head %d, want %+v", got.Next, got.Head, want)
			}
		})
	}
	if _, err := s.Read(context.Background(), Cursor{Session: "unknown"}, 1); !errors.Is(err, ErrNoSession) {
		t.Errorf("unknown session: %v", err)
	}
	for _, limit := range []int{-1, 0, maxPage + 1} {
		if _, err := s.Read(context.Background(), Cursor{Session: "whole"}, limit); !errors.Is(err, ErrInvalid) {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}

func TestNumberingGoesOnAfterEverythingWasCut(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	appendTest(t, s, "s", "1", "2")
	if err := s.Cut(context.Background(), "s", 2, nil); err != nil {
		t.Fatal(err)
	}
	closeTest(t, s)
	s = openTest(t, path, Options{})
	if r := appendTest(t, s, "s", "3"); r[0].Seq != 3 {
		t.Fatalf("numbering restarted at %d", r[0].Seq)
	}
}

func TestCutRefusesAWrongRange(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	appendTest(t, s, "s", "1", "2", "3")
	if err := s.Cut(context.Background(), "s", 2, Payload("sum")); err != nil {
		t.Fatal(err)
	}
	for _, through := range []uint64{0, 1, 2, 4, math.MaxUint64} {
		if err := s.Cut(context.Background(), "s", through, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("cut through %d: %v", through, err)
		}
	}
	if err := s.Cut(context.Background(), "s", 3, make(Payload, MaxSnapshot+1)); !errors.Is(err, ErrInvalid) {
		t.Errorf("oversized snapshot: %v", err)
	}
	if err := s.Cut(context.Background(), "unknown", 1, nil); !errors.Is(err, ErrNoSession) {
		t.Errorf("unknown session: %v", err)
	}
	page, err := s.Read(context.Background(), Cursor{Session: "s"}, 10)
	if err != nil || string(page.Snapshot) != "sum" || page.CutThrough != 2 || len(page.Records) != 1 {
		t.Fatalf("a refused cut changed the session: %v %v", page, err)
	}
}

func TestPagesAreBoundedAndNoticeACutBetweenThem(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	for range 6 {
		appendTest(t, s, "s", strings.Repeat("x", MaxPayload))
	}
	page, err := s.Read(context.Background(), Cursor{Session: "s"}, 2)
	if err != nil || len(page.Records) != 2 || page.Next.Seq != 2 || page.Head != 6 {
		t.Fatalf("page by count: %v %v", page, err)
	}
	if page, err = s.Read(context.Background(), page.Next, maxPage); err != nil || len(page.Records) != maxPageBytes/MaxPayload {
		t.Fatalf("page by bytes: %d records, %v", len(page.Records), err)
	}
	place := Cursor{Session: "s", HostEpoch: s.HostEpoch(), Seq: 2}
	if err := s.Cut(context.Background(), "s", 5, Payload("sum")); err != nil {
		t.Fatal(err)
	}
	page, err = s.Read(context.Background(), place, maxPage)
	if err != nil || page.Reset != ResetCut || page.CutThrough != 5 || string(page.Snapshot) != "sum" || len(page.Records) != 1 {
		t.Fatalf("after a cut between pages: %v %v", page, err)
	}
}

func TestReadNeverSkipsAMissingRecord(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	appendTest(t, s, "s", "1", "2", "3")
	for _, seq := range []int{3, 2} {
		if _, err := s.db.Exec("DELETE FROM records WHERE seq = ?", seq); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(context.Background(), Cursor{"s", s.HostEpoch(), uint64(seq - 1)}, 10); !errors.Is(err, ErrDamaged) {
			t.Errorf("record %d missing: %v", seq, err)
		}
	}
}
