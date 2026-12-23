// Package workerlog keeps what one worker attempt printed: a private record on
// disk that outlives a crash of the process that reads the worker, and bounded
// live views for the clients that watch it.
//
// Nothing here is masked. Files and views hold exactly the bytes they are given,
// and what a worker prints can contain private text. The caller masks it before
// it writes an Attempt, and before a view is shown, logged or sent anywhere.
package workerlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// The files of an attempt, all in its own directory:
//
//	start            format version and limits, written before any output
//	stdout.<offset>  a segment of the output, named by where it starts
//	stderr.<offset>  the same for the error output
//	result           exit code, final record and the checksum of each segment
//
// The segment at offset 0 is the head. After it, segments of a fixed size
// follow each other and only the last two are kept, so the end of the output is
// always on disk while the worker is still running.
const (
	startName  = "start"
	resultName = "result"
	stdoutName = "stdout"
	stderrName = "stderr"

	formatName    = "marshal-workerlog"
	formatVersion = 1

	maxLimit = 64 << 20
	// maxFrame covers the largest final record in its encoded form.
	maxFrame = 2 * maxLimit
)

var (
	// ErrNewerVersion reports an attempt written by a newer version. It is left as it is.
	ErrNewerVersion = errors.New("worker attempt was recorded by a newer version")
	// ErrNotStored reports that Finish could not store the result.
	ErrNotStored = errors.New("worker result was not stored")
	// ErrFinished reports a second result for the same attempt.
	ErrFinished = errors.New("worker attempt already has a result")
	// ErrClosed reports a result for an attempt that was closed without one.
	ErrClosed = errors.New("worker attempt is closed")

	errDamaged = errors.New("file is cut or damaged")
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
)

// Limits bounds what an attempt keeps, in bytes.
type Limits struct {
	// Head is how much of the start of the output is kept.
	Head int64 `json:"head"`
	// Record is the longest final record that is kept whole. At least this
	// much of the end of the output is kept too.
	Record int64 `json:"record"`
	// Stderr is how much of the start of the error output is kept.
	Stderr int64 `json:"stderr"`
}

// DefaultLimits are the limits Marshal applies to a worker's output.
func DefaultLimits() Limits { return Limits{Head: 8 << 20, Record: 1 << 20, Stderr: 64 << 10} }

func (l Limits) validate() error {
	for _, n := range []int64{l.Head, l.Record, l.Stderr} {
		if n < 1 || n > maxLimit {
			return fmt.Errorf("worker attempt limit %d is not between 1 and %d bytes", n, maxLimit)
		}
	}
	return nil
}

// segment is the size of one tail segment: a record of the largest size with
// the newlines around it.
func (l Limits) segment() int64 { return l.Record + 2 }

type file interface {
	io.Writer
	Sync() error
	Close() error
}

// Attempt records one run of one worker.
type Attempt struct {
	root           *os.Root
	limits         Limits
	stdout, stderr *stream

	mu     sync.Mutex
	done   error
	result *result

	// wrap lets a test make a file fail.
	wrap func(name string, f file) file
}

type result struct {
	ExitCode int          `json:"exit_code"`
	Final    []byte       `json:"final,omitempty"`
	Omitted  bool         `json:"final_omitted,omitempty"`
	InHead   bool         `json:"final_in_head,omitempty"`
	Stdout   streamResult `json:"stdout"`
	Stderr   streamResult `json:"stderr"`
}

type streamResult struct {
	Written  int64           `json:"written"`
	Stopped  bool            `json:"stopped,omitempty"`
	Segments []segmentResult `json:"segments,omitempty"`
}

type segmentResult struct {
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
	CRC    uint32 `json:"crc32c"`
}

// Create starts the record of an attempt in dir, which must not exist yet: an
// attempt is never overwritten. Only the owner can read the files.
func Create(dir string, limits Limits) (*Attempt, error) {
	if err := limits.validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return nil, fmt.Errorf("create worker attempt: %w", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create worker attempt: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("create worker attempt: %w", err)
	}
	a := &Attempt{root: root, limits: limits}
	a.stdout = &stream{attempt: a, name: stdoutName, head: limits.Head, tail: limits.segment()}
	a.stderr = &stream{attempt: a, name: stderrName, head: limits.Stderr}
	if err := errors.Join(a.writeFrame(startName, limits), syncParent(dir)); err != nil {
		_ = root.Close()
		_ = os.RemoveAll(dir) // just made, and holds no output yet
		return nil, fmt.Errorf("create worker attempt: %w", err)
	}
	return a, nil
}

// Stdout is where the worker's output goes. Its Write accepts everything and
// never fails, because an error would stop the worker: when a file cannot be
// written, that stream is recorded no further and Finish returns the reason.
func (a *Attempt) Stdout() io.Writer { return a.stdout }

// Stderr is the same for the error output, of which only the start is kept.
func (a *Attempt) Stderr() io.Writer { return a.stderr }

// Finish stores the exit code and the final record, which is the last line of
// the output that is not blank. Call it once the output has ended and the exit
// code is known. Output written afterwards is ignored.
//
// An error that is ErrNotStored means the result is not safely on disk, for
// example because the disk is full; Finish can then be called again. Any other
// error is about the output files only, and the result is stored.
func (a *Attempt) Finish(exitCode int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done != nil {
		return a.done
	}
	var outputErr error
	if a.result == nil {
		out, record, inHead, ok, err := a.stdout.finish(a.limits.Record)
		errOut, _, _, _, err2 := a.stderr.finish(a.limits.Record)
		outputErr = errors.Join(err, err2)
		a.result = &result{Final: record, Omitted: !ok, InHead: inHead, Stdout: out, Stderr: errOut}
	}
	a.result.ExitCode = exitCode
	if err := a.writeFrame(resultName, a.result); err != nil {
		return errors.Join(outputErr, fmt.Errorf("%w: %w", ErrNotStored, err))
	}
	a.done, a.result = ErrFinished, nil
	return errors.Join(outputErr, a.root.Close())
}

// Close releases the files of an attempt that gets no result. After a
// successful Finish it does nothing.
func (a *Attempt) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done != nil {
		return nil
	}
	a.done = ErrClosed
	a.stdout.close()
	a.stderr.close()
	return a.root.Close()
}

func (a *Attempt) create(name string) (file, error) {
	f, err := a.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if a.wrap != nil {
		return a.wrap(name, f), nil
	}
	return f, nil
}

// writeFrame stores value so that a reader finds all of it or can tell that it
// is not all there. The name appears only when the content is on disk.
func (a *Attempt) writeFrame(name string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	data := fmt.Appendf(nil, "%s %d %d %08x\n", formatName, formatVersion, len(body), crc32.Checksum(body, castagnoli))
	data = append(data, body...)
	temporary := name + ".tmp"
	f, err := a.create(temporary)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		err = a.root.Rename(temporary, name)
	}
	if err != nil {
		_ = a.root.Remove(temporary)
		return err
	}
	directory, err := a.root.Open(".")
	return syncDirectory(directory, err)
}

func syncParent(dir string) error {
	parent, err := os.Open(filepath.Dir(dir))
	return syncDirectory(parent, err)
}

func syncDirectory(directory *os.File, err error) error {
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

type stream struct {
	attempt    *Attempt
	name       string
	head, tail int64 // tail is zero when only the head is kept

	mu       sync.Mutex
	closed   bool
	err      error
	written  int64
	segments []*segment
	recent   []byte // the end of the output, for the final record
}

type segment struct {
	segmentResult
	name  string
	limit int64
	file  file
}

func (s *stream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return len(p), nil
	}
	if s.tail > 0 {
		s.recent = append(s.recent, p...)
		if int64(len(s.recent)) > 2*s.tail {
			s.recent = s.recent[:copy(s.recent, s.recent[int64(len(s.recent))-s.tail:])]
		}
	}
	offset := s.written
	s.written += int64(len(p))
	for rest := p; len(rest) > 0 && s.err == nil; {
		current, err := s.at(offset)
		if err != nil {
			s.err = err
			break
		}
		if current == nil {
			break
		}
		part := rest[:min(int64(len(rest)), current.limit-current.Size)]
		n, err := current.file.Write(part)
		if err == nil && n < len(part) {
			err = io.ErrShortWrite
		}
		current.CRC = crc32.Update(current.CRC, castagnoli, part[:n])
		current.Size += int64(n)
		offset += int64(n)
		rest = rest[n:]
		s.err = err
	}
	return len(p), nil
}

// at returns the segment that takes the byte at offset, starting it when the
// one before it is full, or nil when that byte is not kept.
func (s *stream) at(offset int64) (*segment, error) {
	limit := s.head
	if n := len(s.segments); n > 0 {
		last := s.segments[n-1]
		if last.Size < last.limit {
			return last, nil
		}
		limit = s.tail
	}
	if limit == 0 {
		return nil, nil
	}
	name := segmentName(s.name, offset)
	f, err := s.attempt.create(name)
	if err != nil {
		return nil, err
	}
	next := &segment{segmentResult: segmentResult{Offset: offset}, name: name, limit: limit, file: f}
	s.segments = append(s.segments, next)
	if len(s.segments) > 3 {
		// The two newest segments and the head stay.
		oldest := s.segments[1]
		s.segments = slices.Delete(s.segments, 1, 2)
		if err := errors.Join(oldest.file.Close(), s.attempt.root.Remove(oldest.name)); err != nil {
			return nil, err
		}
	}
	return next, nil
}

// finish puts the kept output on disk and picks the final record.
func (s *stream) finish(limit int64) (out streamResult, record []byte, inHead, ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, segment := range s.segments {
		s.err = errors.Join(s.err, segment.file.Sync(), segment.file.Close())
		out.Segments = append(out.Segments, segment.segmentResult)
	}
	if s.err != nil {
		err = fmt.Errorf("record worker %s: %w", s.name, s.err)
	}
	out.Written, out.Stopped = s.written, s.err != nil
	kept := int64(0) // the part of the head that is really on disk
	if len(s.segments) > 0 {
		kept = s.segments[0].Size
	}
	record, inHead, ok = lastRecord(s.recent, s.written, kept, limit)
	record = bytes.Clone(record)
	s.segments, s.recent = nil, nil
	return out, record, inHead, ok, err
}

func (s *stream) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, segment := range s.segments {
		_ = segment.file.Close()
	}
	s.segments, s.recent = nil, nil
}

// lastRecord returns the last line of a stream that is not blank. The end of
// the stream is given, together with its whole length. ok is false when the
// line is longer than limit. inHead reports that the line ends inside the first
// head bytes of the stream.
func lastRecord(end []byte, written, head, limit int64) (record []byte, inHead, ok bool) {
	text := bytes.TrimRight(end, "\r\n\t ")
	i := bytes.LastIndexByte(text, '\n')
	if i < 0 && written > int64(len(end)) {
		return nil, false, false
	}
	record = text[i+1:]
	if int64(len(record)) > limit {
		return nil, false, false
	}
	return record, written-int64(len(end)-len(text)) <= head, true
}

func segmentName(stream string, offset int64) string {
	return stream + "." + strconv.FormatInt(offset, 10)
}

// State says how much of an attempt's result is known.
type State string

const (
	// Finished means the result is there and whole.
	Finished State = "finished"
	// Unfinished means no result was stored. The worker may be running, or
	// Marshal ended before it could store one.
	Unfinished State = "unfinished"
	// Torn means a result was stored and is cut or damaged.
	Torn State = "torn"
)

// Record is what the files of an attempt still show.
type Record struct {
	State State
	// ExitCode is nil unless State is Finished: an unknown exit code is never
	// reported as success.
	ExitCode *int
	// Final is the last line of the output that is not blank. Without a whole
	// result it is taken from the output files, and it is empty when they end
	// in the middle of a line. Such a line is only the last one that was
	// recorded; the caller decides whether it is a provider's final record.
	Final []byte
	// FinalOmitted means that line was longer than the record limit.
	FinalOmitted bool
	// FinalInHead means the line is already part of Stdout.Head, as read.
	FinalInHead bool

	Stdout, Stderr Output
}

// Output is the part of one stream that was kept.
type Output struct {
	// Head is the start of the stream.
	Head []byte
	// Tail is the end of the stream, from TailOffset on. It is empty when Head
	// holds everything.
	Tail       []byte
	TailOffset int64
	// Written is how much the worker printed. Without a whole result it is how
	// far the files reach.
	Written int64
	// Cut means the files do not hold what they should: they end in the middle
	// of a line although no result says the output ended there, or a file is
	// missing, short or damaged.
	Cut bool
	// Stopped means recording ended early because a file could not be written.
	Stopped bool
}

// Load reads an attempt that no process is writing any more. It changes
// nothing. A directory that holds no attempt gives fs.ErrNotExist.
func Load(dir string) (Record, error) {
	record, err := load(dir)
	if err != nil {
		return Record{}, fmt.Errorf("read worker attempt: %w", err)
	}
	return record, nil
}

func load(dir string) (Record, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Record{}, err
	}
	defer root.Close()

	var limits Limits
	err = readFrame(root, startName, &limits)
	if err == nil && limits.validate() != nil {
		err = errDamaged
	}
	if errors.Is(err, errDamaged) {
		limits = Limits{}
	} else if err != nil {
		return Record{}, err
	}
	startWhole := err == nil

	record := Record{State: Finished}
	var stored result
	err = readFrame(root, resultName, &stored)
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		record.State = Unfinished
		if !startWhole {
			record.State = Torn
		}
	case errors.Is(err, errDamaged):
		record.State = Torn
	default:
		return Record{}, err
	}

	var outResult, errResult *streamResult
	if record.State == Finished {
		outResult, errResult = &stored.Stdout, &stored.Stderr
	}
	tail := int64(0)
	if startWhole {
		tail = limits.segment()
	}
	if record.Stdout, err = loadOutput(root, stdoutName, limits.Head, tail, outResult); err != nil {
		return Record{}, err
	}
	if record.Stderr, err = loadOutput(root, stderrName, limits.Stderr, 0, errResult); err != nil {
		return Record{}, err
	}
	if record.State == Finished {
		record.ExitCode = &stored.ExitCode
		record.Final, record.FinalOmitted = stored.Final, stored.Omitted
		record.FinalInHead = stored.InHead && !record.Stdout.Cut
		return record, nil
	}
	if out := record.Stdout; !out.Cut {
		end := out.Head
		if out.TailOffset == int64(len(out.Head)) {
			end = slices.Concat(out.Head, out.Tail)
		} else if len(out.Tail) > 0 {
			end = out.Tail
		}
		limit := limits.Record
		if !startWhole {
			limit = maxLimit
		}
		final, inHead, ok := lastRecord(end, out.Written, int64(len(out.Head)), limit)
		record.Final, record.FinalInHead, record.FinalOmitted = bytes.Clone(final), inHead, !ok
	}
	return record, nil
}

// loadOutput joins the segments of one stream. With a result it compares them
// with what the result says; without one it checks that each segment but the
// last is full. head and tail are zero when the limits are unknown.
func loadOutput(root *os.Root, name string, head, tail int64, stored *streamResult) (Output, error) {
	segments, data, err := readSegments(root, name)
	if err != nil {
		return Output{}, err
	}
	var out Output
	for i, segment := range segments {
		end := segment.Offset + segment.Size
		last := i == len(segments)-1
		switch {
		case segment.Offset == 0:
			out.Head = data[i]
			out.Cut = out.Cut || !last && head > 0 && segment.Size != head
		case out.Tail != nil && segment.Offset == out.TailOffset+int64(len(out.Tail)):
			out.Tail = append(out.Tail, data[i]...)
		default:
			// Output between the head and the last segments is dropped by
			// design. A gap anywhere else is damage.
			out.Cut = out.Cut || i != 1 || tail > 0 && (segment.Offset-head)%tail != 0
			out.Tail, out.TailOffset = data[i], segment.Offset
		}
		out.Cut = out.Cut || segment.Offset > 0 && !last && tail > 0 && segment.Size != tail
		out.Written = end
	}
	if stored != nil {
		out.Written, out.Stopped = stored.Written, stored.Stopped
		out.Cut = !slices.Equal(segments, stored.Segments)
		return out, nil
	}
	out.Cut = out.Cut || len(segments) > 0 && segments[0].Offset != 0
	for _, content := range slices.Backward(data) {
		if rest := bytes.TrimRight(content, "\r\t "); len(rest) > 0 {
			out.Cut = out.Cut || rest[len(rest)-1] != '\n'
			break
		}
	}
	return out, nil
}

func readSegments(root *os.Root, name string) ([]segmentResult, [][]byte, error) {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, nil, err
	}
	var offsets []int64
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), name+".")
		if !ok {
			continue
		}
		offset, err := strconv.ParseInt(suffix, 10, 64)
		if err == nil && offset >= 0 && segmentName(name, offset) == entry.Name() {
			offsets = append(offsets, offset)
		}
	}
	slices.Sort(offsets)
	var segments []segmentResult
	var data [][]byte
	for _, offset := range offsets {
		content, err := readFile(root, segmentName(name, offset), maxLimit+2)
		if err != nil {
			return nil, nil, err
		}
		segments = append(segments, segmentResult{Offset: offset, Size: int64(len(content)), CRC: crc32.Checksum(content, castagnoli)})
		data = append(data, content)
	}
	return segments, data, nil
}

func readFrame(root *os.Root, name string, value any) error {
	data, err := readFile(root, name, maxFrame)
	if err != nil {
		return err
	}
	header, body, ok := bytes.Cut(data, []byte{'\n'})
	fields := strings.Split(string(header), " ")
	if !ok || len(fields) < 2 || fields[0] != formatName {
		return fmt.Errorf("%s: %w", name, errDamaged)
	}
	if version, err := strconv.Atoi(fields[1]); err == nil && version > formatVersion {
		return ErrNewerVersion
	}
	want := fmt.Sprintf("%s %d %d %08x", formatName, formatVersion, len(body), crc32.Checksum(body, castagnoli))
	if string(header) != want || json.Unmarshal(body, value) != nil {
		return fmt.Errorf("%s: %w", name, errDamaged)
	}
	return nil
}

// readFile reads one regular file of the attempt, never a link or a pipe.
func readFile(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return io.ReadAll(io.LimitReader(f, limit))
}
