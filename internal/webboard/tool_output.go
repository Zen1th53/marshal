package webboard

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// outputPath gives the end of what one tool call printed, or without a block
// what the newest turn has changed in the files. A frame has neither of them,
// only ThreadBlock.HasOutput.
const outputPath = "/api/conversation/output"

// ToolOutput answers GET outputPath. Cut means that the beginning of an output,
// or the end of a diff, is not kept. Turn is the key of a diff's turn.
type ToolOutput struct {
	Text string `json:"text"`
	Cut  bool   `json:"cut"`
	Turn string `json:"turn,omitempty"`
}

func (s *Server) serveToolOutput(w http.ResponseWriter, q *http.Request) {
	host := s.conversation.Load()
	if host == nil || host.Output == nil {
		refuse(w, http.StatusServiceUnavailable, "This Board has no conversation of a Marshal host.")
		return
	}
	asked := q.URL.Query()
	src, ok := s.conversationShown()
	if conversation := asked.Get("conversation"); !ok || conversation == "" || src.Conversation != conversation {
		refuse(w, http.StatusConflict, "The Board shows another conversation now.")
		return
	}
	var record uint64 // 0 is the diff
	if block := asked.Get("block"); block != "" {
		if record = s.callNumber(src, asked.Get("turn"), block); record == 0 {
			refuse(w, http.StatusNotFound, "This call is not in the conversation any more.")
			return
		}
	}
	ctx, cancel := context.WithTimeout(q.Context(), conversationWait)
	defer cancel()
	out, err := host.Output(ctx, src.Conversation, record)
	if !s.allowRead(w, q) {
		return
	}
	switch {
	case errors.Is(err, model.ErrNotFound):
		refuse(w, http.StatusNotFound, conversationMask(src, ConversationRefusal(err)))
		return
	case err != nil:
		refuse(w, http.StatusServiceUnavailable, "Marshal's host did not answer.")
		return
	}
	answer := ToolOutput{Text: conversationMask(src, string(out.Text)), Cut: out.Shortened}
	if record == 0 {
		for i, r := range src.Records {
			if r.State != "" && r.Turn.ID == string(out.Turn) {
				answer.Turn = s.threadKey(src.Session, "t"+strconv.FormatUint(src.First+uint64(i)+1, 10), "")
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, answer)
}

// callNumber is the record of a tool call by the key of its row, or 0. A row of
// an earlier part is found only together with the key of its turn.
func (s *Server) callNumber(src ThreadSource, turn, block string) uint64 {
	starts := map[string]string{}
	for i, r := range src.Records {
		n := src.First + uint64(i) + 1
		if id := r.Turn.ID; r.State != "" && starts[id] == "" {
			starts[id] = "t" + strconv.FormatUint(n, 10)
		}
		if r.Event.Kind == chattransport.EventToolUse && s.threadKey(src.Session, starts[r.Event.TurnID], strconv.FormatUint(n, 10)) == block {
			return n
		}
	}
	first := s.turnNumber(src.Session, turn, src.First)
	if first == 0 {
		return 0
	}
	name := "t" + strconv.FormatUint(first, 10)
	for n := first + 1; n <= src.First; n++ {
		if s.threadKey(src.Session, name, strconv.FormatUint(n, 10)) == block {
			return n
		}
	}
	return 0
}
