package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, _ control.SessionCommand, op control.ReadWorkerOutput) (control.SessionReply, error) {
		page, err := h.runtime.ReadWorkerOutput(ctx, op)
		return control.SessionReply{Worker: &page}, err
	})
}

const (
	// endedWorkerOutputs is how many ended workers keep their numbered lines.
	// The output of others is read from the files of their attempt.
	endedWorkerOutputs = 8
	// workerLineCost is what a line costs beside its text, so that empty lines
	// are bounded too.
	workerLineCost = 32

	workerPageLines = 500
	workerPageBytes = 256 << 10
	// workerPageWait is how long a read waits for a worker that is silent.
	workerPageWait = time.Second

	// savedWorkerPage marks a place in the saved files, whose lines have
	// numbers of their own.
	savedWorkerPage uint64 = 1 << 52
)

// workerOutputLog holds the last masked lines of one attempt. The lines are
// numbered from 1 and reading takes nothing out, so any number of viewers can
// read at their own speed. A worker never waits for a viewer: when the log is
// full the oldest lines go. A nil log holds nothing.
type workerOutputLog struct {
	mu    sync.Mutex
	lines []string
	size  int
	last  uint64 // the number of the last line, kept or not
	// writers is how many processes of the attempt may still print.
	writers int
	ended   bool
	exit    *int
	endedAt time.Time
	changed chan struct{}
	// activity is what the lines say the worker does now.
	activity driver.WorkerActivity
}

func (l *workerOutputLog) notifyLocked() {
	if l.changed != nil {
		close(l.changed)
		l.changed = nil
	}
}

// add appends masked text, whole lines or the last one.
func (l *workerOutputLog) add(text string) {
	if l == nil || text == "" {
		return
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		if line == maskedTextLost {
			continue // counted by skip
		}
		l.activity.Line(line, now)
		l.lines = append(l.lines, strings.Clone(line))
		l.size += len(line) + workerLineCost
		l.last++
	}
	drop := 0
	for l.size > workerlog.ViewLimit && drop < len(l.lines)-1 {
		l.size -= len(l.lines[drop]) + workerLineCost
		l.lines[drop] = ""
		drop++
	}
	l.lines = l.lines[drop:]
	l.notifyLocked()
}

// skip counts lines that were lost before they could be masked. They are newer
// than every kept line, so those go too: the numbers stay without a gap.
func (l *workerOutputLog) skip(lost uint64) {
	if l == nil || lost == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines, l.size = nil, 0
	l.last += lost
	l.notifyLocked()
}

// open is one more process of the attempt: the first, or the one that goes on
// after an approval.
func (l *workerOutputLog) open() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.writers++
	l.ended, l.exit = false, nil
	l.mu.Unlock()
	l.activity.Reset()
}

// end is called after the last line. over is false for a worker that stopped
// for an approval and goes on later. A nil exit is not known.
func (l *workerOutputLog) end(over bool, exit *int) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.writers--
	if over && l.writers <= 0 {
		l.ended, l.exit, l.endedAt = true, exit, time.Now()
	}
	l.notifyLocked()
}

// page returns the lines after the given number.
func (l *workerOutputLog) page(after uint64, limit int) (page control.WorkerOutput, changed <-chan struct{}, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if after > l.last {
		return page, nil, errWorkerOutputPlace
	}
	first := l.last - uint64(len(l.lines))
	if after < first {
		page.Skipped, after = first-after, first
	}
	page.Lines, page.Next = workerLines(l.lines[after-first:], limit), after
	page.Next += uint64(len(page.Lines))
	if l.ended && page.Next == l.last {
		page.Ended, page.ExitCode = true, l.exit
	}
	if l.changed == nil {
		l.changed = make(chan struct{})
	}
	return page, l.changed, nil
}

// workerLines is the start of lines, bounded in number and in bytes. No line
// is cut.
func workerLines(lines []string, limit int) []control.Text {
	if limit <= 0 || limit > control.MaxSessionPage {
		limit = workerPageLines
	}
	out, size := []control.Text{}, 0
	for _, line := range lines {
		if size += len(line); len(out) == limit || len(out) > 0 && size > workerPageBytes {
			break
		}
		out = append(out, control.Text(line))
	}
	return out
}

var errWorkerOutputPlace = fmt.Errorf("%w: this place is not in the worker's output; read it from the start", model.ErrConflict)

// workerOutputs holds the output of the workers of this process by attempt.
type workerOutputs struct {
	mu   sync.Mutex
	logs map[string]*workerOutputLog
}

// workerOutput is the live output of an attempt. create starts it with the
// attempt's first worker.
func (r *Runtime) workerOutput(attemptID string, create bool) *workerOutputLog {
	if r == nil || attemptID == "" {
		return nil
	}
	o := &r.workerOutputs
	o.mu.Lock()
	defer o.mu.Unlock()
	if l := o.logs[attemptID]; l != nil || !create {
		return l
	}
	type ended struct {
		id string
		at time.Time
	}
	var old []ended
	for id, l := range o.logs {
		l.mu.Lock()
		if l.ended {
			old = append(old, ended{id, l.endedAt})
		}
		l.mu.Unlock()
	}
	slices.SortFunc(old, func(a, b ended) int { return a.at.Compare(b.at) })
	for i := 0; i <= len(old)-endedWorkerOutputs; i++ {
		delete(o.logs, old[i].id)
	}
	if o.logs == nil {
		o.logs = map[string]*workerOutputLog{}
	}
	l := &workerOutputLog{}
	o.logs[attemptID] = l
	return l
}

func (r *Runtime) dropWorkerOutput(attemptID string) {
	if r == nil {
		return
	}
	r.workerOutputs.mu.Lock()
	delete(r.workerOutputs.logs, attemptID)
	r.workerOutputs.mu.Unlock()
}

// nativeRecorder masks what the native worker of l prints, for its viewers.
// Its driver keeps the files.
func nativeRecorder(l *workerOutputLog) *governedRecorder {
	if l == nil {
		return nil
	}
	g := &governedRecorder{live: l, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go g.run()
	return g
}

// NewestWorkerAttempt is the record of the last worker started for a task.
func NewestWorkerAttempt(root, runID, taskID string) (NativeAgentRecord, bool) {
	// A record that cannot be read names no worker that could be shown.
	records, _ := WorkerAttempts(root)
	for _, record := range slices.Backward(records) {
		if record.RunID == runID && record.TaskID == taskID && record.AttemptID != "" {
			return record, true
		}
	}
	return NativeAgentRecord{}, false
}

// ReadWorkerOutput returns the part of a worker's output after op.After. It
// waits a moment when there is nothing new. It is only a view: it changes
// nothing, and a slow reader loses lines instead of holding up the worker.
func (r *Runtime) ReadWorkerOutput(ctx context.Context, op control.ReadWorkerOutput) (control.WorkerOutput, error) {
	record, err := LoadWorkerAttempt(r.ProjectRoot(), string(op.Attempt))
	if errors.Is(err, fs.ErrNotExist) {
		return control.WorkerOutput{}, fmt.Errorf("%w: nothing is known of this worker", model.ErrNotFound)
	}
	if err != nil {
		return control.WorkerOutput{}, fmt.Errorf("%w: the record of this worker cannot be read", model.ErrUnavailable)
	}
	if record.ID != string(op.Worker) {
		return control.WorkerOutput{}, fmt.Errorf("%w: this attempt belongs to another worker", model.ErrConflict)
	}
	l := r.workerOutput(record.AttemptID, false)
	if l == nil {
		return savedWorkerOutput(r.ProjectRoot(), record, op.After, op.Limit)
	}
	timer := time.NewTimer(workerPageWait)
	defer timer.Stop()
	for {
		page, changed, err := l.page(op.After, op.Limit)
		if err != nil || len(page.Lines) > 0 || page.Skipped > 0 || page.Ended {
			return page, err
		}
		select {
		case <-changed:
		case <-timer.C:
			return page, nil
		case <-ctx.Done():
			return page, ctx.Err()
		}
	}
}

// savedWorkerOutput reads the end of what the attempt left on disk. How many
// lines came before is not known there, so the text says only that some did.
func savedWorkerOutput(root string, record NativeAgentRecord, after uint64, limit int) (control.WorkerOutput, error) {
	none := fmt.Errorf("%w: no output of this worker was kept", model.ErrNotFound)
	if after != 0 && after&savedWorkerPage == 0 {
		return control.WorkerOutput{}, errWorkerOutputPlace
	}
	after &^= savedWorkerPage
	dirs, err := attemptOutput(root, record)
	if err != nil {
		return control.WorkerOutput{}, fmt.Errorf("%w: the saved output of this worker cannot be read", model.ErrUnavailable)
	}
	var lines []string
	var saved workerlog.Record // of the newest process
	found := false
	for i, dir := range dirs {
		process, err := workerlog.Load(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			if i < len(dirs)-1 {
				lines = append(lines, "[An earlier part of the output cannot be read.]")
				continue
			}
			return control.WorkerOutput{}, fmt.Errorf("%w: the saved output of this worker cannot be read", model.ErrUnavailable)
		}
		saved, found = process, true
		if text := savedOutputText(process, 1<<20); text != "" {
			lines = append(lines, strings.Split(strings.TrimSuffix(text, "\n"), "\n")...)
		}
	}
	if !found {
		return control.WorkerOutput{}, none
	}
	if after > uint64(len(lines)) {
		return control.WorkerOutput{}, errWorkerOutputPlace
	}
	page := control.WorkerOutput{Lines: workerLines(lines[after:], limit)}
	next := after + uint64(len(page.Lines))
	page.Next = savedWorkerPage | next
	if next == uint64(len(lines)) {
		if saved.State == workerlog.Finished {
			page.Ended, page.ExitCode = true, saved.ExitCode
		} else if runs, err := processgroup.RunningReference(record.Supervisor); err == nil && !runs {
			page.Ended = true
		}
	}
	return page, nil
}

// attemptOutputs is how many processes of one attempt are read. A worker that
// stops for an approval goes on in a new process.
const attemptOutputs = 16

// attemptOutput lists the folders with the saved output of exactly this attempt,
// one for each of its processes in their order: those from its start until the
// task's next attempt.
func attemptOutput(root string, record NativeAgentRecord) ([]string, error) {
	group, err := savedOutputGroup(root, record.RunID, record.TaskID)
	if err != nil || group == "" {
		return nil, err
	}
	until := int64(math.MaxInt64)
	records, _ := WorkerAttempts(root)
	for _, next := range records {
		if next.RunID == record.RunID && next.TaskID == record.TaskID && next.StartedAt.After(record.StartedAt) {
			until = next.StartedAt.UnixMilli()
			break
		}
	}
	entries, err := os.ReadDir(group)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	found := map[int]string{}
	for _, entry := range entries {
		// Saved times are in whole milliseconds.
		n, ms, ok := attemptStart(entry.Name())
		if ok && entry.IsDir() && ms >= record.StartedAt.UnixMilli() && ms < until {
			found[n] = filepath.Join(group, entry.Name())
		}
	}
	var dirs []string
	for _, n := range slices.Sorted(maps.Keys(found)) {
		dirs = append(dirs, found[n])
	}
	return dirs[max(0, len(dirs)-attemptOutputs):], nil
}

func workerExit(code int, failed bool) *int {
	if code < 0 || code == 0 && failed {
		return nil // a stopped worker, or a failure that is not the program's own
	}
	return &code
}

func attemptStart(name string) (number int, started int64, ok bool) {
	text, rest, _ := strings.Cut(name, "-")
	number, err := strconv.Atoi(text)
	if err != nil {
		return 0, 0, false
	}
	text, _, _ = strings.Cut(rest, "-")
	started, err = strconv.ParseInt(text, 10, 64)
	return number, started, err == nil
}
