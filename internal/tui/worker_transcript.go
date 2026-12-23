package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

const (
	// workerTranscriptKept is how many lines the open view holds. The host
	// keeps more of them.
	workerTranscriptKept = 1000
	// workerTranscriptHeld is the limit while the view is scrolled back: taking
	// lines away at the start would move the text under the reader.
	workerTranscriptHeld = 10 * workerTranscriptKept
	// workerTranscriptWide is the longest line shown.
	workerTranscriptWide  = 2000
	workerTranscriptPause = 150 * time.Millisecond
	workerTranscriptRetry = time.Second
)

// workerTranscriptTitle starts the first line of an open worker, which the
// answer box shows as its title.
const workerTranscriptTitle = "Worker output: "

// workerTranscript is the output of one worker, open in the answer box. It has
// its own place in the output, so two windows can read at different speeds.
// The keys and the closing are those of any answer.
type workerTranscript struct {
	stop context.CancelFunc
	name string
	// seq is the answer it is drawn in; shown is that answer's text (both
	// guarded by Workspace.mu once it is open).
	seq   uint64
	shown string
	// note is a one-line answer that came meanwhile, for the footer.
	note string
	// follow keeps the end in sight; it belongs to the painting loop, like
	// the scroll position.
	follow, painted bool
	// back says the same to the goroutine that reads.
	back atomic.Bool

	// The rest belongs to the goroutine that reads.
	lines []string
	left  int
	// skipped is how many lines were gone before this view could read them.
	skipped uint64
	state   string
}

func (t *workerTranscript) add(lines ...string) {
	for _, line := range lines {
		if r := []rune(line); len(r) > workerTranscriptWide {
			line = string(r[:workerTranscriptWide]) + " …"
		}
		t.lines = append(t.lines, line)
	}
	keep := workerTranscriptKept
	if t.back.Load() {
		keep = workerTranscriptHeld
	}
	if extra := len(t.lines) - keep; extra > 0 {
		t.lines, t.left = append([]string(nil), t.lines[extra:]...), t.left+extra
	}
}

func (t *workerTranscript) text() string {
	out := []string{workerTranscriptTitle + t.name}
	if t.left > 0 {
		out = append(out, "("+count(t.left, "earlier line is", "earlier lines are")+" not shown here)")
	}
	out = append(out, t.lines...)
	out = append(out, "")
	if t.skipped > 0 {
		// At the end, which the view follows: above it would scroll away.
		out = append(out, "("+count(int(t.skipped), "line", "lines")+" skipped)")
	}
	return strings.Join(append(out, t.state), "\n")
}

// openWorker shows the live output of the task's newest worker. It belongs to
// the painting loop, like every key.
func (w *Workspace) openWorker(runID, taskID, name string) {
	if w.boardUI.worker != nil {
		w.boardUI.worker.stop()
	}
	ctx, cancel := context.WithCancel(w.workers.context())
	t := &workerTranscript{stop: cancel, name: cleanBoard(joinDot(name, taskID)), state: "Reading its output …", follow: true}
	text := t.text()
	w.publishBoardAnswer(text, false, nil)
	t.seq, t.shown = w.outputSeq.Load(), text
	w.boardUI.worker, w.boardUI.answerScroll = t, 0
	w.requestRepaint()
	if !w.startBackground(ctx, func(ctx context.Context) {
		defer cancel()
		w.followWorker(ctx, t, runID, taskID)
	}) {
		cancel()
	}
}

// showWorker puts the new text in the open box. It is false once the box is
// closed. When another answer came, the next paint decides what the box shows.
func (w *Workspace) showWorker(ctx context.Context, t *workerTranscript) bool {
	text := t.text()
	w.mu.Lock()
	if ctx.Err() != nil {
		w.mu.Unlock()
		return false
	}
	if w.outputSeq.Load() != t.seq {
		t.shown = text
		w.mu.Unlock()
		w.requestRepaint()
		return true
	}
	if w.state.LastOutput == t.shown {
		w.state.LastOutput = text
	}
	changed := text != t.shown
	w.answer, t.shown = text, text
	w.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
	return true
}

func (w *Workspace) followWorker(ctx context.Context, t *workerTranscript, runID, taskID string) {
	record, ok := app.NewestWorkerAttempt(w.providerRoot(), runID, taskID)
	if !ok {
		t.state = "No worker of this task has printed anything that was kept."
		w.showWorker(ctx, t)
		return
	}
	op := control.ReadWorkerOutput{Worker: control.Ref(record.ID), Attempt: control.Ref(record.AttemptID)}
	for {
		page, err := w.readWorker(ctx, op)
		wait := workerTranscriptPause
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, model.ErrNotFound):
			t.state = "No output of this worker was kept."
			w.showWorker(ctx, t)
			return
		case errors.Is(err, model.ErrConflict) && op.After != 0:
			// The host that numbered the lines is gone.
			op.After, t.lines, t.left, t.skipped = 0, nil, 0, 0
			t.add("(shown again from the start of what is kept)")
			wait = workerTranscriptRetry
		case err != nil:
			t.state = "The output cannot be read now: " + providerDiagnostic(err.Error(), nil) + ". Trying again."
			wait = workerTranscriptRetry
		default:
			t.skipped += page.Skipped
			for _, line := range page.Lines {
				read := workerLine(string(line))
				// A provider that streams says its answer once more in the result.
				if n := len(t.lines) - len(read); n >= 0 && strings.Contains(string(line), `"type":"result"`) && slices.Equal(t.lines[n:], read) {
					continue
				}
				t.add(read...)
			}
			op.After = page.Next
			t.state = "The worker is running."
			if page.Ended {
				t.state = "The worker has ended."
				if page.ExitCode != nil {
					t.state = fmt.Sprintf("The worker has ended (exit code %d).", *page.ExitCode)
				}
			}
		}
		if !w.showWorker(ctx, t) || page.Ended {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// readWorker asks the host of the project. A window that has none runs its
// workers itself.
func (w *Workspace) readWorker(ctx context.Context, op control.ReadWorkerOutput) (control.WorkerOutput, error) {
	if w.journalClient() == nil {
		return w.beatRuntime.Load().ReadWorkerOutput(ctx, op)
	}
	reply, err := w.conversationOperation(ctx, "", uuid.NewString(), op)
	if err != nil {
		return control.WorkerOutput{}, err
	}
	if reply.Worker == nil {
		return control.WorkerOutput{}, fmt.Errorf("%w: the host gave no output", model.ErrUnavailable)
	}
	return *reply.Worker, nil
}

// syncWorkerTranscript runs at every paint, before the answer is read. It ends
// the reading once the box is closed, and reports whether the box shows it. An
// answer of one line, as at the end of a build, goes to the footer and leaves
// the box open.
func (w *Workspace) syncWorkerTranscript() bool {
	ui := &w.boardUI
	t := ui.worker
	if t == nil {
		return false
	}
	w.mu.Lock()
	seq := w.outputSeq.Load()
	if seq != t.seq && t.seq != ui.ackSeq && w.answer != "" && !w.answerIsError && boardAnswerOverlayText(w.answer, false) == "" {
		t.note, w.answer, t.seq = w.answer, t.shown, seq
	}
	open := seq == t.seq && seq != ui.ackSeq
	w.mu.Unlock()
	if !open {
		t.stop()
		ui.worker = nil
		return false
	}
	// Scrolled up, it stays where it is; back at the end, it follows again.
	t.follow = !t.painted || ui.answerScroll >= ui.answerMax
	t.back.Store(!t.follow)
	return true
}

// openLane opens the worker of a lane of the run on the screen.
func (w *Workspace) openLane(worker string) bool {
	p := w.marshalPanel()
	if p == nil {
		return false
	}
	for _, lane := range p.Board.Lanes {
		if lane.Worker == worker && lane.TaskID != "" {
			w.boardUI.lane = worker
			w.openWorker(p.RunID, lane.TaskID, worker)
			return true
		}
	}
	return false
}

// workerLine is one line of a worker as a person reads it, in the words of the
// lane.
func workerLine(line string) []string { return driver.WorkerLine(line) }
