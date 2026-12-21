package workerlog

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

var small = Limits{Head: 64, Record: 30, Stderr: 16}

func create(t *testing.T, limits Limits) (*Attempt, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "attempts", "synthetic_1")
	a, err := Create(dir, limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a, dir
}

func mustLoad(t *testing.T, dir string) Record {
	t.Helper()
	record, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func lines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %04d\n", i)
	}
	return b.String()
}

func TestAttemptKeepsOutputExitCodeAndFinalRecord(t *testing.T) {
	a, dir := create(t, DefaultLimits())
	fmt.Fprint(a.Stdout(), "one\n{\"type\":\"res")
	fmt.Fprint(a.Stderr(), "warning")
	fmt.Fprint(a.Stdout(), "ult\"}\n\n")
	if err := a.Finish(7); err != nil {
		t.Fatal(err)
	}
	got := mustLoad(t, dir)
	if got.State != Finished || got.ExitCode == nil || *got.ExitCode != 7 {
		t.Fatalf("state %q exit %v, want finished with 7", got.State, got.ExitCode)
	}
	if string(got.Final) != `{"type":"result"}` || !got.FinalInHead || got.FinalOmitted {
		t.Fatalf("final %q in head %v omitted %v", got.Final, got.FinalInHead, got.FinalOmitted)
	}
	if string(got.Stdout.Head) != "one\n{\"type\":\"result\"}\n\n" || len(got.Stdout.Tail) != 0 || string(got.Stderr.Head) != "warning" {
		t.Fatalf("stdout %+v stderr %+v", got.Stdout, got.Stderr)
	}
	if got.Stdout.Cut || got.Stderr.Cut || got.Stdout.Stopped || got.Stdout.Written != 23 {
		t.Fatalf("stdout %+v stderr %+v", got.Stdout, got.Stderr)
	}

	if err := a.Finish(0); !errors.Is(err, ErrFinished) {
		t.Fatalf("second Finish = %v", err)
	}
	if n, err := a.Stdout().Write([]byte("late")); n != 4 || err != nil {
		t.Fatalf("Write after Finish = %d, %v", n, err)
	}
	if again := mustLoad(t, dir); *again.ExitCode != 7 || again.Stdout.Written != 23 {
		t.Fatal("the stored result changed after Finish")
	}
}

func TestAttemptWithoutOutput(t *testing.T) {
	a, dir := create(t, DefaultLimits())
	if got := mustLoad(t, dir); got.State != Unfinished || got.ExitCode != nil || got.Stdout.Cut {
		t.Fatalf("before the result: %+v", got)
	}
	if err := a.Finish(0); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, dir); got.State != Finished || *got.ExitCode != 0 || len(got.Final) != 0 || got.FinalOmitted || got.Stdout.Cut {
		t.Fatalf("after the result: %+v", got)
	}
}

// For every length of output and every size of write, the files show the right
// start and end, before the result is stored and after it.
func TestAttemptKeepsStartAndEnd(t *testing.T) {
	for _, chunk := range []int{1, 7, 1000} {
		for n := range 40 {
			a, dir := create(t, small)
			input := lines(n) + "final record\n"
			for rest := input; len(rest) > 0; {
				k := min(chunk, len(rest))
				fmt.Fprint(a.Stdout(), rest[:k])
				rest = rest[k:]
			}
			check := func(state State) {
				got := mustLoad(t, dir)
				out := got.Stdout
				if got.State != state || out.Cut || string(got.Final) != "final record" || out.Written != int64(len(input)) {
					t.Fatalf("chunk %d lines %d: %+v", chunk, n, got)
				}
				if string(out.Head) != input[:min(64, len(input))] {
					t.Fatalf("chunk %d lines %d: head %q", chunk, n, out.Head)
				}
				if len(input) > 64 && string(out.Tail) != input[out.TailOffset:] {
					t.Fatalf("chunk %d lines %d: tail %q at %d", chunk, n, out.Tail, out.TailOffset)
				}
				if missing := int64(len(input)) - int64(len(out.Head)+len(out.Tail)); missing > 0 && len(out.Tail) <= 32 {
					t.Fatalf("chunk %d lines %d: only %d bytes of the end kept", chunk, n, len(out.Tail))
				}
				if got.FinalInHead != (len(input)-1 <= 64) {
					t.Fatalf("chunk %d lines %d: final in head %v", chunk, n, got.FinalInHead)
				}
			}
			check(Unfinished)
			if files, _ := filepath.Glob(filepath.Join(dir, "stdout.*")); len(files) > 3 {
				t.Fatalf("%d output files kept", len(files))
			}
			if err := a.Finish(0); err != nil {
				t.Fatal(err)
			}
			check(Finished)
		}
	}
}

func TestFinalRecordLimit(t *testing.T) {
	for size, omitted := range map[int]bool{30: false, 31: true, 500: true} {
		a, dir := create(t, small)
		record := strings.Repeat("r", size)
		fmt.Fprint(a.Stdout(), lines(20)+record+"\n")
		for _, state := range []State{Unfinished, Finished} {
			if state == Finished {
				if err := a.Finish(0); err != nil {
					t.Fatal(err)
				}
			}
			got := mustLoad(t, dir)
			if got.State != state || got.FinalOmitted != omitted || !omitted && string(got.Final) != record || omitted && len(got.Final) != 0 {
				t.Errorf("size %d %s: final %q omitted %v", size, got.State, got.Final, got.FinalOmitted)
			}
		}
	}
}

// Without a result, output that stops inside a line is not passed off as a
// final record.
func TestUnfinishedOutputCutInTheMiddle(t *testing.T) {
	for _, before := range []string{"", "done\n", lines(20)} {
		a, dir := create(t, small)
		fmt.Fprint(a.Stdout(), before+`{"type":"resu`)
		a.Close()
		got := mustLoad(t, dir)
		if got.State != Unfinished || got.ExitCode != nil || !got.Stdout.Cut || len(got.Final) != 0 {
			t.Fatalf("%+v", got)
		}
		if err := a.Finish(0); !errors.Is(err, ErrClosed) {
			t.Fatalf("Finish after Close = %v", err)
		}
	}
}

// A result cut at any byte is recognised, and the output still shows the final
// record.
func TestCutResultIsRecognised(t *testing.T) {
	a, dir := create(t, small)
	fmt.Fprint(a.Stdout(), lines(20)+"final record\n")
	if err := a.Finish(0); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, resultName)
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := [][]byte{append(bytes.Clone(whole), 'x')}
	for i := range whole {
		damaged = append(damaged, whole[:i])
		flipped := bytes.Clone(whole)
		flipped[i] ^= 1
		damaged = append(damaged, flipped)
	}
	for _, data := range damaged {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(dir)
		if errors.Is(err, ErrNewerVersion) {
			continue // a changed version digit is refused, not read
		}
		if err != nil {
			t.Fatal(err)
		}
		if got.State != Torn || got.ExitCode != nil || string(got.Final) != "final record" {
			t.Fatalf("%q was read as %+v", data, got)
		}
	}
}

func TestCutOutputIsRecognised(t *testing.T) {
	a, dir := create(t, small)
	fmt.Fprint(a.Stdout(), lines(30)+"final record\n")
	fmt.Fprint(a.Stderr(), "warning\n")
	if err := a.Finish(3); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "std*"))
	if err != nil || len(files) != 4 {
		t.Fatalf("files %v, %v", files, err)
	}
	for _, path := range files {
		whole, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, change := range []func() error{
			func() error { return os.WriteFile(path, whole[:len(whole)/2], 0o600) },
			func() error { return os.WriteFile(path, make([]byte, len(whole)), 0o600) },
			func() error { return os.Remove(path) },
		} {
			if err := change(); err != nil {
				t.Fatal(err)
			}
			got := mustLoad(t, dir)
			cut := got.Stdout.Cut
			if strings.HasPrefix(filepath.Base(path), stderrName) {
				cut = got.Stderr.Cut && !got.Stdout.Cut
			}
			if !cut || got.State != Finished || *got.ExitCode != 3 || string(got.Final) != "final record" {
				t.Fatalf("%s: %+v", filepath.Base(path), got)
			}
		}
		if err := os.WriteFile(path, whole, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := mustLoad(t, dir); got.Stdout.Cut || got.Stderr.Cut {
		t.Fatal("restored files are still reported as cut")
	}
}

// Without a result only the layout can show damage.
func TestCutSegmentIsRecognisedWithoutResult(t *testing.T) {
	for _, index := range []int{0, 1} {
		a, dir := create(t, small)
		fmt.Fprint(a.Stdout(), lines(30))
		a.Close()
		if got := mustLoad(t, dir); got.Stdout.Cut {
			t.Fatalf("whole files reported as cut: %+v", got.Stdout)
		}
		segments, data, err := readSegments(openRoot(t, dir), stdoutName)
		if err != nil || len(segments) != 3 {
			t.Fatalf("%d segments, %v", len(segments), err)
		}
		path := filepath.Join(dir, segmentName(stdoutName, segments[index].Offset))
		if err := os.WriteFile(path, data[index][:10], 0o600); err != nil {
			t.Fatal(err)
		}
		if got := mustLoad(t, dir); !got.Stdout.Cut || len(got.Final) != 0 {
			t.Fatalf("segment %d cut: %+v", index, got)
		}
	}
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func TestDamagedStartStillShowsTheResult(t *testing.T) {
	a, dir := create(t, small)
	fmt.Fprint(a.Stdout(), lines(20)+"final record\n")
	if err := os.Truncate(filepath.Join(dir, startName), 5); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, dir); got.State != Torn || got.ExitCode != nil || string(got.Final) != "final record" {
		t.Fatalf("without a result: %+v", got)
	}
	if err := a.Finish(2); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, dir); got.State != Finished || *got.ExitCode != 2 || got.Stdout.Cut || string(got.Final) != "final record" {
		t.Fatalf("with a result: %+v", got)
	}
}

func TestNewerVersionIsRefused(t *testing.T) {
	for _, name := range []string{startName, resultName} {
		a, dir := create(t, small)
		if err := a.Finish(0); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		data := []byte(formatName + " 2 something this version cannot know\n")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); !errors.Is(err, ErrNewerVersion) {
			t.Fatalf("%s: Load = %v", name, err)
		}
		if left, _ := os.ReadFile(path); !bytes.Equal(left, data) {
			t.Fatalf("%s was changed", name)
		}
	}
}

func TestAttemptFilesArePrivate(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	a, dir := create(t, small)
	fmt.Fprint(a.Stdout(), lines(20))
	fmt.Fprint(a.Stderr(), "warning\n")
	if err := a.Finish(0); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, path := range []string{filepath.Dir(dir), dir} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("directory mode %v, %v", info.Mode(), err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.Mode() != 0o600 {
			t.Errorf("%s has mode %v, %v", entry.Name(), info.Mode(), err)
		}
		seen++
	}
	if seen != 6 { // start, result, three of stdout, one of stderr
		t.Errorf("%d files, want 6: %v", seen, entries)
	}
}

func TestCreateNeverReusesADirectory(t *testing.T) {
	_, dir := create(t, small)
	if _, err := Create(dir, small); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("Create over an attempt = %v", err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(link, small); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("Create over a link = %v", err)
	}
	for _, limits := range []Limits{{}, {Head: 1, Record: 1}, {Head: 1, Record: maxLimit + 1, Stderr: 1}} {
		if _, err := Create(filepath.Join(t.TempDir(), "x"), limits); err == nil {
			t.Errorf("limits %+v accepted", limits)
		}
	}
}

func TestLoadReadsOnlyRealFiles(t *testing.T) {
	if _, err := Load(t.TempDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load of an empty directory = %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("private\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, plant := range map[string]func(string) error{
		"link": func(path string) error { return os.Symlink(outside, path) },
		"pipe": func(path string) error { return syscall.Mkfifo(path, 0o600) },
	} {
		_, dir := create(t, small)
		if err := plant(filepath.Join(dir, "stdout.0")); err != nil {
			t.Fatal(err)
		}
		if got, err := Load(dir); err == nil {
			t.Errorf("%s was read: %+v", name, got)
		}
	}
}

// fullDisk accepts room bytes over all files and then has no space.
type fullDisk struct{ room int }

type fullFile struct {
	file
	disk *fullDisk
}

func (d *fullDisk) wrap(_ string, f file) file { return &fullFile{f, d} }

func (f *fullFile) Write(p []byte) (int, error) {
	n, err := f.file.Write(p[:min(len(p), f.disk.room)])
	f.disk.room -= n
	if err == nil && n < len(p) {
		err = syscall.ENOSPC
	}
	return n, err
}

func TestFullDiskNeverStopsTheWorker(t *testing.T) {
	input := lines(30) + "final record\n"
	for room := range 200 {
		a, dir := create(t, small)
		disk := &fullDisk{room: room}
		a.wrap = disk.wrap
		// The same copy loop that stands behind a process's output.
		if n, err := io.Copy(a.Stdout(), struct{ io.Reader }{strings.NewReader(input)}); n != int64(len(input)) || err != nil {
			t.Fatalf("room %d: copied %d, %v", room, n, err)
		}
		if err := a.Finish(4); !errors.Is(err, ErrNotStored) || !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("room %d: Finish on a full disk = %v", room, err)
		}
		if got := mustLoad(t, dir); got.State != Unfinished || got.ExitCode != nil {
			t.Fatalf("room %d: %+v", room, got)
		}
		disk.room = 1 << 20 // space was freed
		if err := a.Finish(4); err != nil {
			t.Fatalf("room %d: second Finish = %v", room, err)
		}
		got := mustLoad(t, dir)
		if got.State != Finished || *got.ExitCode != 4 || string(got.Final) != "final record" {
			t.Fatalf("room %d: %+v", room, got)
		}
		if out := got.Stdout; !out.Stopped || out.Cut || out.Written != int64(len(input)) || !strings.HasPrefix(input, string(out.Head)) {
			t.Fatalf("room %d: %+v", room, out)
		}
	}
}

// When only the output did not fit, the result is stored and says so.
func TestFullDiskIsReportedWithTheResult(t *testing.T) {
	a, dir := create(t, small)
	disk := &fullDisk{room: 20}
	a.wrap = disk.wrap
	fmt.Fprint(a.Stdout(), lines(30)+"final record\n")
	disk.room = 1 << 20
	err := a.Finish(0)
	if !errors.Is(err, syscall.ENOSPC) || errors.Is(err, ErrNotStored) {
		t.Fatalf("Finish = %v", err)
	}
	if got := mustLoad(t, dir); got.State != Finished || string(got.Final) != "final record" || !got.Stdout.Stopped || got.Stderr.Stopped {
		t.Fatalf("%+v", got)
	}
}

// FinalInHead lets a caller leave the final record out of what it adds to the
// head, so it must not be claimed for a head that does not hold the record.
func TestFinalRecordMissingFromTheHead(t *testing.T) {
	const input = "one\nfinal record\n"
	a, dir := create(t, small)
	disk := &fullDisk{room: 5}
	a.wrap = disk.wrap
	fmt.Fprint(a.Stdout(), input)
	disk.room = 1 << 20
	if err := a.Finish(0); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("Finish = %v", err)
	}
	if got := mustLoad(t, dir); string(got.Final) != "final record" || !got.Stdout.Stopped || got.FinalInHead {
		t.Errorf("full disk: %+v", got)
	}

	a, dir = create(t, small)
	fmt.Fprint(a.Stdout(), input)
	if err := a.Finish(0); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, dir); !got.FinalInHead {
		t.Errorf("whole head: %+v", got)
	}
	if err := os.Truncate(filepath.Join(dir, "stdout.0"), 5); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, dir); string(got.Final) != "final record" || !got.Stdout.Cut || got.FinalInHead {
		t.Errorf("cut head: %+v", got)
	}
}
