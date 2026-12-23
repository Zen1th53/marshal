package hostlog

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The tests below run this test binary again as the host that is killed.
const helperEnv = "MARSHAL_HOSTLOG_TEST_HELPER"

func TestMain(m *testing.M) {
	if role := os.Getenv(helperEnv); role != "" {
		if err := helper(role, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helperCommand(t *testing.T, role string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = append(os.Environ(), helperEnv+"="+role)
	return cmd
}

func helper(role string, args []string) error {
	ctx := context.Background()
	options := Options{Project: testProject}
	switch role {
	case "steps": // path, step, occurrence: die at that point of the script
		count, _ := strconv.Atoi(args[2])
		options.step = func(name string) {
			if name == args[1] {
				if count--; count == 0 {
					_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
					select {}
				}
			}
		}
		s, err := Open(ctx, args[0], options)
		if err != nil {
			return err
		}
		for batch := range 3 {
			records, err := s.Append(ctx, "s", batchOf(batch)...)
			if err != nil {
				return err
			}
			fmt.Println("head", records[len(records)-1].Seq)
		}
		if err := s.Cut(ctx, "s", 4, Payload("sum 1-4")); err != nil {
			return err
		}
		fmt.Println("cut 4")
		return s.Close()
	case "endless": // path: append until killed
		s, err := Open(ctx, args[0], options)
		if err != nil {
			return err
		}
		for batch := 0; ; batch++ {
			records, err := s.Append(ctx, "s", batchOf(batch)...)
			if err != nil {
				return err
			}
			fmt.Println("head", records[len(records)-1].Seq)
		}
	case "hold": // path: own the journal until killed
		s, err := Open(ctx, args[0], options)
		if err != nil {
			return err
		}
		if _, err := s.Append(ctx, "s", entry("held")); err != nil {
			return err
		}
		fmt.Println("ready")
		select {}
	case "short": // path: writes stop in the middle at a file size limit
		signal.Ignore(syscall.SIGXFSZ)
		s, err := Open(ctx, args[0], options)
		if err != nil {
			return err
		}
		if _, err := s.Append(ctx, "s", batchOf(0)...); err != nil {
			return err
		}
		info, err := os.Stat(args[0] + "-wal")
		if err != nil {
			return err
		}
		var limit syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			return err
		}
		unlimited := limit
		for extra := range 40 {
			limit.Cur = uint64(info.Size()) + uint64(extra)*500
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
				return err
			}
			_, err := s.Append(ctx, "s", entry(strings.Repeat("x", 30_000)))
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &unlimited); err != nil {
				return err
			}
			if err == nil {
				return errors.New("an append over the file size limit succeeded")
			}
		}
		records, err := s.Append(ctx, "s", batchOf(1)...)
		if err != nil {
			return err
		}
		fmt.Println("head", records[len(records)-1].Seq)
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	}
	return errors.New("unknown helper role")
}

const batchSize = 3

func batchOf(batch int) []Entry {
	entries := make([]Entry, batchSize)
	for i := range entries {
		entries[i] = entry(payloadOf(uint64(batch*batchSize + i + 1)))
	}
	return entries
}

// payloadOf spans several pages for some records, so a half record would show.
func payloadOf(seq uint64) string {
	return fmt.Sprintf("record %d ", seq) + strings.Repeat(strconv.FormatUint(seq%10, 10), int(seq%4)*3000)
}

// checkWhole opens a journal a dead host left behind. Whatever is there must
// be whole batches with whole records, and the next number must follow.
func checkWhole(t *testing.T, path string, wantHead, wantCut uint64) (head uint64) {
	t.Helper()
	s := openTest(t, path, Options{})
	defer closeTest(t, s)
	records := readAll(t, s, "s")
	var cut uint64
	if page, err := s.Read(context.Background(), Cursor{Session: "s"}, 1); err == nil {
		head, cut = page.Head, page.CutThrough
		if cut > 0 && string(page.Snapshot) != "sum 1-4" {
			t.Fatalf("the cut has the snapshot %q", []byte(page.Snapshot))
		}
	}
	for _, r := range records {
		if string(r.Payload) != payloadOf(r.Seq) {
			t.Fatalf("record %d is not whole", r.Seq)
		}
	}
	if head%batchSize != 0 || uint64(len(records)) != head-cut {
		t.Fatalf("head %d, cut %d, %d records: a batch is incomplete", head, cut, len(records))
	}
	if head < wantHead || cut < wantCut {
		t.Fatalf("head %d cut %d: the host had already confirmed head %d cut %d", head, cut, wantHead, wantCut)
	}
	if r := appendTest(t, s, "s", "next"); r[0].Seq != head+1 {
		t.Fatalf("the next record is %d after head %d", r[0].Seq, head)
	}
	return head
}

// confirmed reads what the helper reported as durable before it died.
func confirmed(output string) (head, cut uint64) {
	for line := range strings.Lines(output) {
		_, _ = fmt.Sscanf(line, "head %d\n", &head)
		_, _ = fmt.Sscanf(line, "cut %d\n", &cut)
	}
	return head, cut
}

func wasKilled(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
}

func TestKilledAtEveryStep(t *testing.T) {
	// The script writes three batches of three and one cut; the counts below
	// are how often it passes each step. One more run than that must survive.
	for step, times := range map[string]int{
		"create file": 1, "create mode": 1, "create tables": 1, "create rename": 1,
		"begin": 4, "insert record": 9, "move head": 3,
		"remove records": 1, "save snapshot": 1,
		"before commit": 4, "after commit": 4,
	} {
		for n := 1; n <= times+1; n++ {
			t.Run(fmt.Sprintf("%s %d", step, n), func(t *testing.T) {
				path := testPath(t)
				output, err := helperCommand(t, "steps", path, step, strconv.Itoa(n)).Output()
				if n > times {
					if err != nil {
						t.Fatalf("the script did not finish: %v", err)
					}
				} else if !wasKilled(err) {
					t.Fatalf("the host was not killed: %v", err)
				}
				head, cut := confirmed(string(output))
				got := checkWhole(t, path, head, cut)
				if step == "after commit" && n <= 3 && got != uint64(n*batchSize) {
					t.Fatalf("head %d after commit %d", got, n)
				}
				if step != "after commit" && got != head {
					t.Fatalf("head %d, but only %d was committed", got, head)
				}
			})
		}
	}
}

func TestKilledAtRandomMoments(t *testing.T) {
	for round := range 15 {
		path := testPath(t)
		cmd := helperCommand(t, "endless", path)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(out)
		var head uint64
		for lines.Scan() {
			if h, _ := confirmed(lines.Text() + "\n"); h > head {
				head = h
			}
			if head >= uint64(batchSize*(round*7+1)) {
				_ = cmd.Process.Kill()
			}
		}
		if err := cmd.Wait(); !wasKilled(err) {
			t.Fatalf("the host was not killed: %v", err)
		}
		if checkWhole(t, path, head, 0) == 0 {
			t.Fatal("nothing was written")
		}
	}
}

func TestSecondProcessWaitsForTheFirstToEnd(t *testing.T) {
	path := testPath(t)
	cmd := helperCommand(t, "hold", path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "ready\n" {
		t.Fatalf("helper: %q %v", line, err)
	}
	if _, err := Open(context.Background(), path, Options{Project: testProject}); !errors.Is(err, ErrInUse) {
		t.Errorf("a second host: %v", err)
	}
	_ = cmd.Process.Kill()
	if err := cmd.Wait(); !wasKilled(err) {
		t.Fatal(err)
	}
	s := openTest(t, path, Options{})
	if r := appendTest(t, s, "s", "mine"); r[0].Seq != 2 {
		t.Fatalf("seq %d after the other host", r[0].Seq)
	}
}

func TestShortWritesLeaveNoHalfRecord(t *testing.T) {
	path := testPath(t)
	cmd := helperCommand(t, "short", path)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if !wasKilled(err) {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	head, _ := confirmed(string(output))
	if head != 2*batchSize {
		t.Fatalf("head %d after failed writes", head)
	}
	if got := checkWhole(t, path, head, 0); got != head {
		t.Fatalf("a failed append came back: head %d", got)
	}
}

// copyJournal copies the files as a kill at this moment would leave them.
func copyJournal(t *testing.T, path string) string {
	t.Helper()
	target := testPath(t)
	for _, suffix := range []string{"", "-wal"} {
		content, err := os.ReadFile(path + suffix)
		if err == nil {
			err = os.WriteFile(target+suffix, content, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return target
}

func writeJournal(t *testing.T, db, wal []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	for suffix, content := range map[string][]byte{"": db, "-wal": wal} {
		if err := os.WriteFile(path+suffix, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// The log and the checkpoint are the two places where SQLite itself writes in
// several steps. Their files are cut or mixed here at many offsets.
func TestTornWrites(t *testing.T) {
	path := testPath(t)
	s := openTest(t, path, Options{})
	if _, err := s.db.Exec("PRAGMA wal_autocheckpoint = 0"); err != nil {
		t.Fatal(err)
	}
	for batch := range 4 {
		if _, err := s.Append(context.Background(), "s", batchOf(batch)...); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return content
	}
	db, wal := read(path), read(path+"-wal")
	if _, err := s.db.Exec("PRAGMA wal_checkpoint(PASSIVE)"); err != nil {
		t.Fatal(err)
	}
	merged := read(path)
	closeTest(t, s)
	if len(merged) <= len(db) || len(wal) < 20*4096 {
		t.Fatalf("the test has too little to tear: %d %d %d", len(db), len(merged), len(wal))
	}

	const frame = 4096 + 24
	offsets := []int{0, 1, 31, 32}
	for at := 32; at < len(wal); at += frame {
		offsets = append(offsets, at, at+10, at+24, at+2000)
	}
	offsets = append(offsets, len(wal)-1, len(wal))
	seen := map[uint64]bool{}
	var previous uint64
	for _, at := range offsets {
		at = min(at, len(wal))
		head := checkWhole(t, writeJournal(t, db, wal[:at]), 0, 0)
		if head < previous {
			t.Fatalf("head went from %d to %d with a longer log", previous, head)
		}
		previous = head
		seen[head] = true
	}
	if len(seen) != 5 || previous != 4*batchSize {
		t.Fatalf("torn logs gave the heads %v", seen)
	}
	// A page that never reached the disk leaves zeros inside the log.
	for at := 32; at+frame <= len(wal); at += 3 * frame {
		damaged := append([]byte{}, wal...)
		clear(damaged[at+24 : at+1024])
		checkWhole(t, writeJournal(t, db, damaged), 0, 0)
	}
	// A kill during a checkpoint: part of the pages are in the file already,
	// the log is still whole.
	for at := 0; at <= len(merged); at += 1500 {
		mixed := append([]byte{}, merged[:at]...)
		if at < len(db) {
			mixed = append(mixed, db[at:]...)
		}
		checkWhole(t, writeJournal(t, mixed, wal), 4*batchSize, 0)
	}
}
