package webboard

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// The output of a worker is a read, like the run details. The page names a task
// once; after that it sends back the signed place it was given, so an open view
// stays with one attempt also when the task gets another.
const workerOutputPath = "/api/worker-output"

const workerOutputPageKind = "worker-output"

// WorkerEntry is what one printed line says, as a person reads it. Result marks
// the provider's closing line, which can repeat the answer before it.
type WorkerEntry struct {
	Lines  []string `json:"lines"`
	Result bool     `json:"result,omitempty"`
}

// WorkerOutputPart is the output after a place. Skipped lines are not kept any
// more. ExitCode is nil when it is not known.
type WorkerOutputPart struct {
	Entries  []WorkerEntry
	Skipped  uint64
	Next     uint64
	Ended    bool
	ExitCode *int
}

// WorkerOutputSource finds the newest worker of a task and reads what it
// printed. Read may wait a moment for a worker that is silent.
type WorkerOutputSource struct {
	Newest func(ctx context.Context, task string) (worker, attempt string, err error)
	Read   func(ctx context.Context, worker, attempt string, after uint64) (WorkerOutputPart, error)
}

type workerOutputPointer struct {
	atomic.Pointer[WorkerOutputSource]
}

// ConfigureWorkerOutput enables the view of a worker's output.
func (s *Server) ConfigureWorkerOutput(c WorkerOutputSource) { s.workerOutput.Store(&c) }

// WorkerOutputReply is the body of GET /api/worker-output. Restarted says that
// the place was gone and the entries start again.
type WorkerOutputReply struct {
	Entries   []WorkerEntry `json:"entries"`
	Skipped   uint64        `json:"skipped,omitempty"`
	Restarted bool          `json:"restarted,omitempty"`
	Next      string        `json:"next,omitempty"`
	Ended     bool          `json:"ended,omitempty"`
	ExitCode  *int          `json:"exitCode,omitempty"`
}

func (s *Server) serveWorkerOutput(w http.ResponseWriter, q *http.Request) {
	src := s.workerOutput.Load()
	if src == nil || src.Newest == nil || src.Read == nil {
		s.detailsFail(w, http.StatusNotFound, "Worker output is not available on this Board.")
		return
	}
	var worker, attempt string
	var after uint64
	if id := q.URL.Query().Get("id"); id != "" {
		c, ok := s.readPage(id)
		if ok {
			worker, attempt, ok = strings.Cut(c.Subject, "\n")
		}
		place, err := strconv.ParseUint(c.Cursor, 10, 64)
		if !ok || c.Kind != workerOutputPageKind || err != nil {
			s.detailsFail(w, http.StatusBadRequest, "That page is not one this Board gave out.")
			return
		}
		after = place
	} else {
		var err error
		if worker, attempt, err = src.Newest(q.Context(), q.URL.Query().Get("task")); err != nil {
			s.workerOutputFail(w, err, "No worker of this task has printed anything that was kept.")
			return
		}
	}
	var reply WorkerOutputReply
	part, err := src.Read(q.Context(), worker, attempt, after)
	if errors.Is(err, model.ErrConflict) && after != 0 {
		// The host that numbered the lines is gone.
		reply.Restarted = true
		part, err = src.Read(q.Context(), worker, attempt, 0)
	}
	if !s.allowRead(w, q) {
		return
	}
	if err != nil {
		s.workerOutputFail(w, err, "No output of this worker was kept.")
		return
	}
	reply.Entries = make([]WorkerEntry, 0, len(part.Entries))
	for _, e := range part.Entries {
		lines := make([]string, 0, len(e.Lines))
		for _, line := range e.Lines {
			// Not plain: a worker's lines keep their indentation.
			lines = append(lines, redaction.Private(strings.ToValidUTF8(line, "?")))
		}
		reply.Entries = append(reply.Entries, WorkerEntry{Lines: lines, Result: e.Result})
	}
	reply.Skipped, reply.Ended, reply.ExitCode = part.Skipped, part.Ended, part.ExitCode
	if !part.Ended {
		reply.Next = s.signPage(pageClaims{Kind: workerOutputPageKind, Subject: worker + "\n" + attempt, Cursor: strconv.FormatUint(part.Next, 10)})
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Server) workerOutputFail(w http.ResponseWriter, err error, none string) {
	if errors.Is(err, model.ErrNotFound) {
		s.detailsFail(w, http.StatusNotFound, none)
		return
	}
	s.detailsFail(w, http.StatusServiceUnavailable, "The output cannot be read now.")
}
