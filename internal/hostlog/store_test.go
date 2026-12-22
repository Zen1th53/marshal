package hostlog

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const testProject = "project-1"

func testPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), FileName)
}

func openTest(t *testing.T, path string, options Options) *Store {
	t.Helper()
	if options.Project == "" {
		options.Project = testProject
	}
	s, err := Open(context.Background(), path, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func closeTest(t *testing.T, s *Store) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func entry(payload string) Entry { return Entry{Kind: "test", Payload: Payload(payload)} }

func appendTest(t *testing.T, s *Store, session string, payloads ...string) []Record {
	t.Helper()
	var entries []Entry
	for _, p := range payloads {
		entries = append(entries, entry(p))
	}
	records, err := s.Append(context.Background(), session, entries...)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// readAll follows the pages from the beginning and checks the numbering.
func readAll(t *testing.T, s *Store, session string) []Record {
	t.Helper()
	page, err := s.Read(context.Background(), Cursor{Session: session}, maxPage)
	if errors.Is(err, ErrNoSession) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	records := page.Records
	for page.Next.Seq < page.Head {
		if page, err = s.Read(context.Background(), page.Next, maxPage); err != nil {
			t.Fatal(err)
		}
		if page.Reset != ResetNone {
			t.Fatalf("reset %q between pages", page.Reset)
		}
		records = append(records, page.Records...)
	}
	for i, r := range records {
		if want := page.CutThrough + uint64(i) + 1; r.Seq != want {
			t.Fatalf("record %d has seq %d, want %d", i, r.Seq, want)
		}
	}
	return records
}

func TestEnvelopeSurvivesReopen(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	first, err := s.Append(context.Background(), "chat",
		Entry{Generation: 2, Run: "run/1", Task: "T1", Turn: "u1", Call: "toolu_1", Kind: "event", Payload: Payload("\x00\xff{}")},
		Entry{Generation: 1, Kind: "late"}, // an older generation is recorded too
	)
	if err != nil {
		t.Fatal(err)
	}
	other := appendTest(t, s, "worker", "w")
	if first[0].Seq != 1 || first[1].Seq != 2 || other[0].Seq != 1 {
		t.Fatalf("sessions are not numbered on their own: %v %v", first, other)
	}
	if r := first[0]; r.Schema != SchemaVersion || r.Project != testProject || r.HostEpoch != s.HostEpoch() || r.At.Location() != time.UTC || time.Since(r.At) > time.Minute {
		t.Fatalf("envelope is incomplete: %+v", r)
	}
	if got := readAll(t, s, "chat"); !reflect.DeepEqual(got, first) {
		t.Fatalf("read %+v, appended %+v", got, first)
	}
	epoch := s.HostEpoch()
	closeTest(t, s)

	s = openTest(t, path, Options{})
	if s.HostEpoch() == epoch {
		t.Fatal("two host runs share an epoch")
	}
	next := appendTest(t, s, "chat", "after restart")
	if next[0].Seq != 3 || next[0].HostEpoch != s.HostEpoch() {
		t.Fatalf("numbering did not go on after a restart: %+v", next[0])
	}
	if got := readAll(t, s, "chat"); !reflect.DeepEqual(got, append(first, next...)) {
		t.Fatalf("after a restart read %+v", got)
	}
}

func TestReturnedRecordDoesNotShareCallersBytes(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	payload := Payload("before")
	records, err := s.Append(context.Background(), "s", Entry{Kind: "k", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	copy(payload, "AFTER!")
	if string(records[0].Payload) != "before" {
		t.Fatal("a caller's later change reached the record")
	}
}

func TestConcurrentAppendsLeaveNoGap(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				if _, err := s.Append(context.Background(), "s", entry("a"), entry("b")); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if got := len(readAll(t, s, "s")); got != 320 {
		t.Fatalf("%d records, want 320", got)
	}
}

func TestInvalidValuesAreRefusedWithoutEcho(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	const canary = "synthetic canary secret"
	many := make([]Entry, MaxBatch+1)
	for i := range many {
		many[i] = entry("")
	}
	big := Entry{Kind: "k", Payload: make(Payload, MaxPayload)}
	for name, c := range map[string]struct {
		session string
		entries []Entry
	}{
		"session":       {canary, []Entry{entry("")}},
		"empty session": {"", []Entry{entry("")}},
		"no entries":    {"s", nil},
		"batch":         {"s", many},
		"batch bytes":   {"s", []Entry{big, big, big, big, big, big, big, big, entry("x")}},
		"kind":          {"s", []Entry{{Kind: canary}}},
		"no kind":       {"s", []Entry{{}}},
		"link":          {"s", []Entry{{Kind: "k", Turn: canary}}},
		"long link":     {"s", []Entry{{Kind: "k", Call: strings.Repeat("x", maxLink+1)}}},
		"generation":    {"s", []Entry{{Kind: "k", Generation: math.MaxUint64}}},
		"payload":       {"s", []Entry{{Kind: "k", Payload: append(Payload(canary), big.Payload...)}}},
		"second entry":  {"s", []Entry{entry("fine"), {}}},
	} {
		_, err := s.Append(context.Background(), c.session, c.entries...)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		} else if strings.Contains(err.Error(), "canary") {
			t.Errorf("%s: the error repeats the value: %v", name, err)
		}
	}
	if got := readAll(t, s, "s"); got != nil {
		t.Fatalf("a refused append left %v", got)
	}
}

func TestFilesArePrivate(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	path := testPath(t)
	s := openTest(t, path, Options{})
	appendTest(t, s, "s", "x")
	check := func() {
		t.Helper()
		for _, suffix := range []string{"", "-wal", "-shm", ".lock"} {
			info, err := os.Lstat(path + suffix)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode() != 0o600 {
				t.Errorf("%q has mode %v", FileName+suffix, info.Mode())
			}
		}
	}
	check()
	closeTest(t, s)
	for _, suffix := range []string{"", ".lock"} {
		if err := os.Chmod(path+suffix, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s = openTest(t, path, Options{})
	appendTest(t, s, "s", "y")
	check()
}

func TestLinkedFilesAreRefused(t *testing.T) {
	for _, suffix := range []string{"", ".lock"} {
		for name, link := range map[string]func(string, string) error{"symbolic": os.Symlink, "hard": os.Link} {
			path := testPath(t)
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := link(target, path+suffix); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(context.Background(), path, Options{Project: testProject}); err == nil {
				_ = s.Close()
				t.Errorf("%s link at %q was accepted", name, suffix)
			}
			content, _ := os.ReadFile(target)
			info, err := os.Stat(target)
			if err != nil || string(content) != "mine" || info.Mode() != 0o644 {
				t.Errorf("%s link at %q: the target was changed", name, suffix)
			}
		}
	}
}

func TestOnlyOneStoreAtATime(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	if _, err := Open(context.Background(), path, Options{Project: testProject}); !errors.Is(err, ErrInUse) {
		t.Fatalf("a second store: %v", err)
	}
	appendTest(t, s, "s", "still works")
	closeTest(t, s)
	closeTest(t, s) // twice is safe
	if _, err := s.Append(context.Background(), "s", entry("")); err == nil {
		t.Fatal("append after close succeeded")
	}
	openTest(t, path, Options{})
}

// rawDB changes a closed journal the way another build could have.
func rawDB(t *testing.T, path string, statements ...string) {
	t.Helper()
	db, err := openDB(path, "rw")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

// files returns every file of the journal except the lock and SQLite's shared
// memory, which holds no content.
func files(t *testing.T, path string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(filepath.Dir(path), func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || strings.HasSuffix(p, ".lock") || strings.HasSuffix(p, "-shm") {
			return err
		}
		content, err := os.ReadFile(p)
		got[filepath.Base(p)] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// checkUntouched allows only a new empty log, which SQLite makes for reading.
func checkUntouched(t *testing.T, path string, before map[string]string) {
	t.Helper()
	after := files(t, path)
	for name, content := range before {
		if got, ok := after[name]; !ok || got != content {
			t.Errorf("%s was changed", name)
		}
	}
	for name, content := range after {
		if _, ok := before[name]; !ok && content != "" {
			t.Errorf("%s was added", name)
		}
	}
}

func TestNewerSchemaIsRefusedAndLeftAlone(t *testing.T) {
	for _, hot := range []bool{false, true} {
		t.Run(fmt.Sprintf("write-ahead log present %v", hot), func(t *testing.T) {
			path := testPath(t)
			s := openTest(t, path, Options{})
			appendTest(t, s, "s", "from the future")
			closeTest(t, s)
			rawDB(t, path, "PRAGMA user_version = 2")
			if hot {
				// A copy of an open journal is what a killed host leaves behind.
				db, err := openDB(path, "rw")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec("PRAGMA user_version = 3"); err != nil {
					t.Fatal(err)
				}
				path = copyJournal(t, path)
			}
			before := files(t, path)
			if hot && before[FileName+"-wal"] == "" {
				t.Fatal("the test has no write-ahead log")
			}
			_, err := Open(context.Background(), path, Options{Project: testProject})
			if !errors.Is(err, ErrNewerSchema) || !strings.Contains(err.Error(), "update Marshal") {
				t.Fatalf("got %v", err)
			}
			checkUntouched(t, path, before)
		})
	}
}

func TestNewerRecordIsRefused(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	appendTest(t, s, "s", "x")
	closeTest(t, s)
	rawDB(t, path, "UPDATE records SET schema = 2")
	if _, err := Open(context.Background(), path, Options{Project: testProject}); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("got %v", err)
	}
}

func TestForeignFilesAreRefusedAndLeftAlone(t *testing.T) {
	journal := func(t *testing.T, path string) {
		closeTest(t, openTest(t, path, Options{Project: "another"}))
	}
	for name, c := range map[string]struct {
		make func(*testing.T, string)
		want error
	}{
		"other project": {journal, ErrNotJournal},
		"other database": {func(t *testing.T, path string) {
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec("CREATE TABLE mine (x)"); err != nil {
				t.Fatal(err)
			}
		}, ErrNotJournal},
		"text": {func(t *testing.T, path string) {
			if err := os.WriteFile(path, bytes.Repeat([]byte("not a database\n"), 500), 0o600); err != nil {
				t.Fatal(err)
			}
		}, ErrDamaged},
		"empty": {func(t *testing.T, path string) {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, ErrNotJournal},
		"log without its journal": {func(t *testing.T, path string) {
			if err := os.WriteFile(path+"-wal", []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, ErrDamaged},
	} {
		t.Run(name, func(t *testing.T) {
			path := testPath(t)
			c.make(t, path)
			before := files(t, path)
			if _, err := Open(context.Background(), path, Options{Project: testProject}); !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			checkUntouched(t, path, before)
		})
	}
}

func TestGapsAreFoundAtOpen(t *testing.T) {
	for name, statement := range map[string]string{
		"middle":        "DELETE FROM records WHERE seq = 2",
		"first":         "DELETE FROM records WHERE seq = 1",
		"last":          "DELETE FROM records WHERE seq = 3",
		"all":           "DELETE FROM records",
		"no session":    "DELETE FROM sessions",
		"moved head":    "UPDATE sessions SET head = 4",
		"shifted range": "UPDATE records SET seq = seq + 10",
	} {
		t.Run(name, func(t *testing.T) {
			path := testPath(t)
			s := openTest(t, path, Options{})
			appendTest(t, s, "s", "1", "2", "3")
			closeTest(t, s)
			rawDB(t, path, statement)
			if _, err := Open(context.Background(), path, Options{Project: testProject}); !errors.Is(err, ErrDamaged) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestGrowthIsBoundedAndNothingIsDropped(t *testing.T) {
	const limit = 1 << 20
	path := testPath(t)
	s := openTest(t, path, Options{MaxBytes: limit})
	payload := strings.Repeat("x", 10_000)
	var full error
	for full == nil {
		_, full = s.Append(context.Background(), "s", entry(payload))
	}
	if !errors.Is(full, ErrFull) {
		t.Fatal(full)
	}
	kept := readAll(t, s, "s")
	if len(kept) < limit/len(payload)/2 {
		t.Fatalf("only %d records fit", len(kept))
	}
	head := uint64(len(kept))
	// Reading still works, and a cut makes room again, many times over, in a
	// file that stays within the limit.
	for range 5 {
		if err := s.Cut(context.Background(), "s", head, Payload("summary")); err != nil {
			t.Fatal(err)
		}
		for range len(kept) - 1 {
			head++
			if r := appendTest(t, s, "s", payload); r[0].Seq != head {
				t.Fatalf("seq %d, want %d", r[0].Seq, head)
			}
		}
	}
	closeTest(t, s)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > limit+limit/10 {
		t.Fatalf("the file has %d bytes with a limit of %d", info.Size(), limit)
	}
	// A limit lowered later refuses growth and still allows a cut.
	s = openTest(t, path, Options{MaxBytes: limit / 2})
	if _, err := s.Append(context.Background(), "s", entry(payload)); !errors.Is(err, ErrFull) {
		t.Fatalf("append over a lowered limit: %v", err)
	}
	if err := s.Cut(context.Background(), "s", head-60, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDiskFullLosesNothingAndRecovers(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	appendTest(t, s, "s", "first")
	// SQLite reports the same result as for a full disk.
	if _, err := s.db.Exec("PRAGMA max_page_count = 20"); err != nil {
		t.Fatal(err)
	}
	_, err := s.Append(context.Background(), "s", entry("small"), entry(strings.Repeat("x", 200_000)))
	if !errors.Is(err, ErrNoSpace) {
		t.Fatalf("got %v", err)
	}
	if got := readAll(t, s, "s"); len(got) != 1 {
		t.Fatalf("%d records after a failed append, want 1", len(got))
	}
	if _, err := s.db.Exec("PRAGMA max_page_count = 100000"); err != nil {
		t.Fatal(err)
	}
	if r := appendTest(t, s, "s", "second"); r[0].Seq != 2 {
		t.Fatalf("the failed append used up a number: %d", r[0].Seq)
	}
}

func TestCanceledAppendLeavesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := openTest(t, testPath(t), Options{step: func(name string) {
		if name == "move head" {
			cancel()
		}
	}})
	if _, err := s.Append(ctx, "s", entry("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if got := readAll(t, s, "s"); got != nil {
		t.Fatalf("a canceled append left %d records", len(got))
	}
}

func TestCanaryStaysInsideThePayload(t *testing.T) {
	const canary = "synthetic-canary-7f3a91"
	path := testPath(t)
	s := openTest(t, path, Options{})
	records := appendTest(t, s, "s", canary, strings.Repeat(canary, 2000))
	page, err := s.Read(context.Background(), Cursor{Session: "s"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if string(page.Records[0].Payload) != canary {
		t.Fatal("the payload was changed")
	}
	hexCanary := fmt.Sprintf("%x", canary)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		for _, value := range []any{records, page, records[0].Payload, entry(canary), &page} {
			out := fmt.Sprintf(verb, value)
			if strings.Contains(out, canary) || strings.Contains(out, hexCanary) || strings.Contains(out, "115 121 110") {
				t.Errorf("%s of %T shows the payload", verb, value)
			}
		}
	}
	if _, err := s.db.Exec("PRAGMA max_page_count = 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(context.Background(), "s", entry(strings.Repeat(canary, 20_000))); err == nil || strings.Contains(err.Error(), canary) {
		t.Fatalf("error of a failed write: %v", err)
	}

	// A cut takes the bytes out of every file, not only out of the index.
	if err := s.Cut(context.Background(), "s", 2, Payload("summary")); err != nil {
		t.Fatal(err)
	}
	for name, content := range files(t, path) {
		if strings.Contains(content, canary) {
			t.Errorf("%s still has the removed payload", name)
		}
	}
}

// Every table is there from the start, so none has to be added to a journal
// that a released version made. Using every part of the journal adds nothing.
func TestNewJournalHasEveryTable(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	schema := func() (list []string) {
		rows, err := s.db.Query("SELECT type || ' ' || name FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			list = append(list, name)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return list
	}
	want := []string{
		"index decisions_by_session", "index queue_message", "index queue_turn", "index receipts_open", "index receipts_under_way",
		"table checkpoints", "table decisions", "table journal", "table queue", "table receipts", "table records", "table sessions", "table transcript",
		"trigger queue_text",
	}
	if got := schema(); !reflect.DeepEqual(got, want) {
		t.Fatalf("a new journal has %q, want %q", got, want)
	}
	if err := messageScript(s); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddQueued(ctx, "s", "q", false, Payload("text")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decisions(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendTranscript(ctx, "s", TranscriptEntry{Entry: entry("x"), Shown: true}); err != nil {
		t.Fatal(err)
	}
	if got := schema(); !reflect.DeepEqual(got, want) {
		t.Fatalf("use changed the tables to %q, want %q", got, want)
	}
}

// The size limit covers a whole conversation, not only its records: messages,
// waiting messages and the transcript are refused in the same way, and a
// refused one leaves nothing behind.
func TestGrowthLimitCoversEveryPart(t *testing.T) {
	ctx := context.Background()
	const limit = 512 << 10
	s := openTest(t, testPath(t), Options{MaxBytes: limit})
	text := Payload(strings.Repeat("x", 30_000))
	for name, add := range map[string]func(i int) error{
		"message": func(i int) error {
			_, err := s.SaveMessage(ctx, "messages", Message{ID: fmt.Sprint("m", i), Text: text, Record: Payload("saved")})
			return err
		},
		"waiting message": func(i int) error {
			_, err := s.AddQueued(ctx, "waiting", fmt.Sprint("q", i), false, text)
			return err
		},
		"transcript": func(int) error {
			_, err := s.AppendTranscript(ctx, "shown", TranscriptEntry{Entry: Entry{Kind: "k", Payload: text}, Shown: true})
			return err
		},
	} {
		var err error
		for i := 0; err == nil && i <= limit/len(text); i++ {
			err = add(i)
		}
		if !errors.Is(err, ErrFull) {
			t.Errorf("%s over the limit: %v", name, err)
		}
	}
	var used int64
	if err := s.db.QueryRow("SELECT (page_count - freelist_count) * page_size FROM pragma_page_count, pragma_freelist_count, pragma_page_size").Scan(&used); err != nil || used > limit {
		t.Fatalf("%d bytes are used with a limit of %d: %v", used, limit, err)
	}
}
