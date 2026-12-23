package webboard

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/model"
)

// diffSourcesPath lists what else the diff of a task can be switched to. Each
// choice is an ID that GET /api/details/page takes, like a page of the task's
// own diff.
const diffSourcesPath = "/api/diff-sources"

// DiffChoice is one source. Its ID is the source's own and never reaches the
// page, which gets a signed one.
type DiffChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// DiffSources reads the project's own diffs.
type DiffSources struct {
	List func(context.Context) ([]DiffChoice, error)
	Read func(ctx context.Context, id string) (DiffPart, error)
}

type diffSourcesPointer struct{ atomic.Pointer[DiffSources] }

// ConfigureDiffSources enables the switch of a diff.
func (s *Server) ConfigureDiffSources(c DiffSources) { s.diffSources.Store(&c) }

// sourceScope binds a source to the Board and not to a run: it does not change
// with the run on screen.
const sourceScope = "project"

func (s *Server) serveDiffSources(w http.ResponseWriter, q *http.Request) {
	src := s.diffSources.Load()
	if src == nil || src.List == nil {
		refuse(w, http.StatusNotFound, "This Board has no other diffs.")
		return
	}
	ctx, cancel := context.WithTimeout(q.Context(), conversationWait)
	defer cancel()
	// Without a repository there may still be a turn.
	list, _ := src.List(ctx)
	out := struct {
		Sources []DiffChoice `json:"sources"`
	}{Sources: []DiffChoice{}}
	for _, c := range list {
		out.Sources = append(out.Sources, DiffChoice{
			ID:    s.signPage(pageClaims{Scope: sourceScope, Kind: "source", Subject: c.ID}),
			Label: plain(c.Label, 200),
		})
	}
	if thread, part, ok := s.turnDiff(ctx, ""); ok && part.Text != "" {
		out.Sources = append(out.Sources, DiffChoice{
			ID:    s.signPage(pageClaims{Scope: sourceScope, Kind: "turn", Subject: thread.Conversation}),
			Label: "Last turn",
		})
	}
	if !s.allowRead(w, q) {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// turnDiff is what the newest reply of the shown chat changed; ok is false when
// its engine does not tell that, or when the chat is not conversation any more.
func (s *Server) turnDiff(ctx context.Context, conversation string) (thread ThreadSource, part DiffPart, ok bool) {
	host := s.conversation.Load()
	thread, shown := s.conversationShown()
	if host == nil || host.Output == nil || !shown || thread.Conversation == "" || conversation != "" && thread.Conversation != conversation {
		return thread, part, false
	}
	out, err := host.Output(ctx, thread.Conversation, 0)
	if err != nil {
		return thread, part, false
	}
	part.Text = conversationMask(thread, string(out.Text))
	if out.Shortened {
		part.Note = "The diff is long; only its beginning is shown."
	}
	return thread, part, true
}

// serveDiffSource answers a page of a source; false means that c is not one.
func (s *Server) serveDiffSource(w http.ResponseWriter, q *http.Request, c pageClaims) bool {
	if c.Scope != sourceScope || c.Kind != "source" && c.Kind != "turn" {
		return false
	}
	ctx, cancel := context.WithTimeout(q.Context(), conversationWait)
	defer cancel()
	var part DiffPart
	var err error
	if c.Kind == "turn" {
		var ok bool
		if _, part, ok = s.turnDiff(ctx, c.Subject); !ok {
			err = model.ErrNotFound
		}
	} else if src := s.diffSources.Load(); src == nil || src.Read == nil {
		err = model.ErrNotFound
	} else {
		part, err = src.Read(ctx, c.Subject)
	}
	if !s.allowRead(w, q) {
		return true
	}
	switch {
	case errors.Is(err, model.ErrNotFound):
		s.detailsFail(w, http.StatusNotFound, "This diff is not there any more.")
	case err != nil:
		s.detailsFail(w, http.StatusServiceUnavailable, "The diff could not be read.")
	default:
		writeJSON(w, http.StatusOK, DiffReply{Text: plainCode(part.Text, diffPageChars), Note: plain(part.Note, DetailChars)})
	}
	return true
}
