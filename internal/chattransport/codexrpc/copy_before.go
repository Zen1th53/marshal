//go:build governed

package codexrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	copyTurnsPage = 20
	copyTurnPages = 500
)

// ForkBefore copies a conversation up to the turn before a message, which it
// names by the ID the message was sent with. The conversation itself stays as it
// is, and so do the files. It refuses when Codex does not have the message.
func (s *Session) ForkBefore(ctx context.Context, ref chattransport.SessionRef, message string) (chattransport.SessionRef, error) {
	g, err := s.copier(ctx, ref)
	if err != nil {
		return chattransport.SessionRef{}, err
	}
	last, err := g.turnBefore(ctx, ref.ID, message)
	if err != nil {
		return chattransport.SessionRef{}, err
	}
	return g.fork(ctx, ref, last)
}

// turnBefore finds the turn that ended before the one with a message.
func (g *generation) turnBefore(ctx context.Context, thread, message string) (string, error) {
	fail := func(err error) (string, error) {
		return "", verdict("the turns of session "+chattransport.OneLine(thread, 80), err)
	}
	before, cursor := "", ""
	for range copyTurnPages {
		params := map[string]any{"threadId": thread, "limit": copyTurnsPage, "sortDirection": "asc", "itemsView": "full"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := g.request(ctx, "thread/turns/list", params)
		if err != nil {
			return fail(err)
		}
		var page struct {
			Data []struct {
				ID    string `json:"id"`
				Items []struct {
					ClientID string `json:"clientId"`
				} `json:"items"`
			} `json:"data"`
			Next string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return fail(errors.New("the reply cannot be read"))
		}
		for _, turn := range page.Data {
			for _, item := range turn.Items {
				if item.ClientID != message {
					continue
				}
				if before == "" {
					return "", chattransport.Refuse(errors.New("this is the first message of the conversation; start a new one instead"))
				}
				return before, nil
			}
			before = turn.ID
		}
		if page.Next == "" || page.Next == cursor {
			break
		}
		cursor = page.Next
	}
	return "", chattransport.Refuse(fmt.Errorf("%w: Codex has no such message in this conversation", chattransport.ErrUnsupported))
}
