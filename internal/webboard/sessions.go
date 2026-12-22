package webboard

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

type conversationEntry struct {
	ID        control.Ref `json:"id"`
	Provider  control.Ref `json:"provider"`
	Title     string      `json:"title"`
	Pinned    bool        `json:"pinned"`
	Own       bool        `json:"own"`
	UpdatedAt *time.Time  `json:"updatedAt,omitempty"`
}

// Use the conversation endpoint's owner, origin and current-thread checks.
// Only offer actions on entries in this project's actual list.
func sessionAction(ctx context.Context, host *ConversationControl, src ThreadSource, req conversationRequest) (ConversationReply, error) {
	reply, err := host.Do(ctx, "", "", control.ListSessions{})
	if err != nil {
		return ConversationReply{}, err
	}
	if reply.Sessions == nil {
		return ConversationReply{}, model.ErrUnavailable
	}
	list := reply.Sessions
	done := ConversationReply{Status: "done", More: list.More}
	var target *control.SessionEntry
	for i := range list.Sessions {
		e := &list.Sessions[i]
		if e.Session == req.Target {
			target = e
		}
		if req.Action != "sessions" {
			continue
		}
		title := e.OwnName
		if title == "" {
			title = e.Title
		}
		row := conversationEntry{ID: e.Session, Provider: e.Provider, Title: conversationMask(src, string(title)), Pinned: e.Pinned, Own: e.Own}
		if !e.UpdatedAt.IsZero() {
			row.UpdatedAt = &e.UpdatedAt
		}
		done.Sessions = append(done.Sessions, row)
	}
	if req.Action == "sessions" {
		for _, note := range list.Notes {
			done.Notes = append(done.Notes, conversationMask(src, string(note)))
		}
		return done, nil
	}
	if target == nil {
		return ConversationReply{}, &conversationRefusal{model.ErrConflict, "Refresh the list of conversations."}
	}
	id := string(target.Session)
	switch req.Action {
	case "resume":
		if host.Resume == nil || target.Own {
			return ConversationReply{}, &conversationRefusal{model.ErrUnavailable, "Open it in the terminal with /sessions."}
		}
		reply, err = host.Resume(ctx, src.Conversation, id, req.Request)
	case "pin", "unpin", "rename":
		var op control.LabelSession
		if req.Action == "rename" {
			if conversationMask(src, req.Text) != req.Text {
				return ConversationReply{}, &conversationRefusal{model.ErrPolicyDenied, "Choose a name without private information."}
			}
			op.OwnName = &req.Text
		} else {
			pinned := req.Action == "pin"
			op.Pinned = &pinned
		}
		reply, err = host.Do(ctx, id, req.Request, op)
	default:
		return ConversationReply{}, model.ErrInvalid
	}
	if err != nil {
		return ConversationReply{}, err
	}
	if reply.State == control.Accepted {
		return ConversationReply{Status: "pending"}, nil
	}
	return done, nil
}
