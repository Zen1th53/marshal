package usage

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"time"
)

// rolloutTail is what the tail of one rollout file has yielded so far: the
// rate-limit reports and the newest turn_context in its last tailBytes.
// A watch keeps one per file so that a later read parses only the bytes
// appended since, and none when the size and mtime are unchanged. The
// result is the same as reading the whole tail again.
type rolloutTail struct {
	info os.FileInfo // identity at the last read; nil before the first
	size int64
	mod  time.Time
	// off is where the next read starts: the end of the last complete
	// line. midLine means off is inside a line that began before the
	// tail, which the next read skips through its newline.
	off     int64
	midLine bool
	// mark is what stood right before off. An append leaves it as it is.
	mark    []byte
	entries []rolloutEntry // oldest first
	// model is the newest turn_context line's model ("" when that line
	// names none), at modelStart; hasModel is false when the tail has none.
	model      string
	modelStart int64
	hasModel   bool
}

// rolloutEntry is one line of the tail that carries rate_limits, decoded.
type rolloutEntry struct {
	start  int64 // byte offset of the line
	id     string
	report Quota
	valid  bool
}

var (
	rateLimitsMarker  = []byte(`"rate_limits"`)
	turnContextMarker = []byte(`"turn_context"`)
)

// update brings t up to the file at path. buf is reused between reads.
func (t *rolloutTail) update(path string, buf *[]byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if t.info != nil && os.SameFile(t.info, info) && info.Size() == t.size && info.ModTime().Equal(t.mod) {
		return nil // Unchanged: nothing to read.
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err = f.Stat(); err != nil {
		return err
	}
	size := info.Size()
	floor := max(0, size-tailBytes) // lines starting at or before floor are outside the tail
	// Start again from the tail on a new file at this path, a truncated or
	// rewritten one, or an append longer than the tail.
	if t.info == nil || !os.SameFile(t.info, info) || size < t.size ||
		size == t.size && !info.ModTime().Equal(t.mod) || t.off < floor {
		*t = rolloutTail{off: floor, midLine: floor > 0}
	}
	if n := int64(len(t.mark)); n > 0 {
		now := make([]byte, n)
		if _, err := f.ReadAt(now, t.off-n); err != nil || !bytes.Equal(now, t.mark) {
			// Rewritten in place, not appended to.
			*t = rolloutTail{off: floor, midLine: floor > 0}
		}
	}
	from := t.off
	n := int(size - from)
	if cap(*buf) < n {
		*buf = make([]byte, n)
	}
	data := (*buf)[:n]
	read, err := f.ReadAt(data, from)
	if err != nil && !errors.Is(err, io.EOF) {
		*t = rolloutTail{}
		return err
	}
	data = data[:read]
	size = from + int64(read)
	pos := 0
	if t.midLine {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			pos = len(data)
		} else {
			pos, t.midLine = i+1, false
		}
	}
	for !t.midLine {
		i := bytes.IndexByte(data[pos:], '\n')
		if i < 0 {
			break // A partial last line is read again when it ends.
		}
		line := bytes.TrimRight(data[pos:pos+i], "\r")
		start := from + int64(pos)
		if bytes.Contains(line, rateLimitsMarker) {
			id, report, valid := codexLogReport(line)
			t.entries = append(t.entries, rolloutEntry{start: start, id: id, report: report, valid: valid})
		}
		if bytes.Contains(line, turnContextMarker) {
			t.model, t.modelStart, t.hasModel = rolloutModel(line), start, true
		}
		pos += i + 1
	}
	t.off = from + int64(pos)
	if seen := data[:pos]; len(seen) > 0 {
		t.mark = slices.Clone(seen[max(0, len(seen)-64):])
	}
	t.info, t.size, t.mod = info, size, info.ModTime()
	// Lines that slid out of the tail no longer count.
	if floor = max(0, size-tailBytes); floor > 0 {
		t.entries = slices.DeleteFunc(t.entries, func(e rolloutEntry) bool { return e.start <= floor })
		if t.hasModel && t.modelStart <= floor {
			t.model, t.hasModel = "", false
		}
	}
	return nil
}

// reports is the file's reports by limit id and the diagnostic for its main
// limit, as readCodexRollout defines them. They are worked out on every
// call: an undated report counts only while the file's mtime mod is recent.
func (t *rolloutTail) reports(now, mod time.Time) (map[string]Quota, Quota) {
	diagnostic := Quota{Reason: ReasonNotReported}
	reports := make(map[string]Quota)
	// Newest first, as the tail scan visits them.
	for i := len(t.entries) - 1; i >= 0; i-- {
		e := t.entries[i]
		report := e.report
		report.Windows = slices.Clone(report.Windows)
		switch {
		case !e.valid:
			if e.id == "" && diagnostic.Reason == ReasonNotReported {
				diagnostic = report
			}
		case report.AsOf.IsZero() && (now.Before(mod) || now.Sub(mod) >= staleAfter):
			if e.id == "" && diagnostic.Reason == ReasonNotReported {
				diagnostic = Quota{Reason: ReasonStale}
			}
		default:
			reports[e.id] = mergeCodexReports(reports[e.id], report)
		}
	}
	return reports, diagnostic
}

// rolloutTails keeps a rolloutTail per rollout file and one read buffer.
type rolloutTails struct {
	files map[string]*rolloutTail
	buf   []byte
}

// tail is the kept tail of path, a new one when there is none.
func (ts *rolloutTails) tail(path string) *rolloutTail {
	if ts == nil {
		return new(rolloutTail)
	}
	if ts.files == nil {
		ts.files = make(map[string]*rolloutTail)
	}
	t := ts.files[path]
	if t == nil {
		t = new(rolloutTail)
		ts.files[path] = t
	}
	return t
}

// keep forgets the tails of files no longer read.
func (ts *rolloutTails) keep(files []rolloutFile) {
	if ts == nil {
		return
	}
	for path := range ts.files {
		if !slices.ContainsFunc(files, func(f rolloutFile) bool { return f.path == path }) {
			delete(ts.files, path)
		}
	}
}

func (ts *rolloutTails) buffer() *[]byte {
	if ts == nil {
		return new([]byte)
	}
	return &ts.buf
}
