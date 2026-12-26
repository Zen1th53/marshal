package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/wire"
)

const (
	resuming = "session/resume"

	pages = 5 // of the list of conversations that are read at most
)

// earlier is the method that opens the conversation of the order. It adds to params
// what an earlier one needs.
func (s *Session) earlier(can abilities, params map[string]any) (method string, err error) {
	switch {
	case s.order.Resume == "":
		return "session/new", nil
	case s.order.Copy && !can.copies:
		return "", &Problem{Text: s.kind.title + " cannot copy a conversation."}
	case !s.order.Copy && !can.resumes:
		return "", &Problem{Text: s.kind.title + " cannot go on with an earlier conversation.", Gone: true}
	}
	params["sessionId"] = s.order.Resume
	if s.order.Copy {
		return "session/fork", nil
	}
	return resuming, nil
}

// missing says so when the engine refused because it does not have the conversation.
func (s *Session) missing(err error) error {
	var refused *wire.Error
	if s.order.Resume != "" && errors.As(err, &refused) && refused.Code == wire.NotThere {
		return &Problem{Text: s.kind.title + " does not have this earlier conversation any more.", Gone: true}
	}
	return err
}

// ID is the engine's own name of the conversation, for Order.Resume.
func (s *Session) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

// Talk is a conversation that the engine has kept.
type Talk struct {
	ID, Title string
	At        time.Time // when it was used last; zero is not known
}

// real is a folder without the links in its path.
func real(folder string) string {
	if found, err := filepath.EvalSymlinks(folder); err == nil {
		return found
	}
	return folder
}

// Talks lists the conversations that the engine has kept of a folder, the newest
// first. more says that there are still others. The error is a *Problem or the end of
// ctx.
func (s *Session) Talks(ctx context.Context, folder string) (all []Talk, more bool, err error) {
	s.mu.Lock()
	can := s.can.lists
	s.mu.Unlock()
	if !can {
		return nil, false, &Problem{Text: s.kind.title + " does not tell its earlier conversations."}
	}
	params := map[string]string{"cwd": folder}
	for range pages {
		raw, err := s.client.Call(ctx, "session/list", params)
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			return nil, false, s.explain(err)
		}
		var in struct {
			Sessions []struct {
				ID     string `json:"sessionId"`
				Folder string `json:"cwd"`
				Title  string `json:"title"`
				At     string `json:"updatedAt"`
			} `json:"sessions"`
			Next string `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &in) != nil {
			return nil, false, &Problem{Text: s.kind.title + " gave a list of conversations that Marshal cannot read."}
		}
		for _, one := range in.Sessions {
			if one.ID != "" && real(one.Folder) == real(folder) {
				at, _ := time.Parse(time.RFC3339, one.At)
				all = append(all, Talk{ID: one.ID, Title: first(plain(one.Title, 120), "Without a title"), At: at})
			}
		}
		if in.Next == "" {
			return all, false, nil
		}
		params["cursor"] = in.Next
	}
	return all, true, nil
}
