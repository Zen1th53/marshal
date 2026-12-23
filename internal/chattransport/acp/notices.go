package acp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	maxNotice       = 1000 // characters of a notice
	maxEarlyNotices = 8    // notices kept from before the session is open
)

// noticed puts a word of the agent's program into the conversation as a notice.
// It is no failure: a turn that fails says so at its end.
func (g *generation) noticed(raw json.RawMessage) {
	var in struct {
		Severity string `json:"severity"`
		Title    string `json:"title"`
		About    string `json:"description"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	title, about := strings.TrimSpace(in.Title), strings.TrimSpace(in.About)
	text := title
	if title == "" {
		text = about
	} else if about != "" {
		text += ": " + about
	}
	if text == "" {
		return
	}
	says := ": "
	switch in.Severity {
	case "warning":
		says = " warns: "
	case "error":
		says = " reports an error: "
	}
	e := chattransport.Event{Kind: chattransport.EventError, Text: g.s.options.Name + says + chattransport.OneLine(text, maxNotice)}
	e.Note = chattransport.NoteWarning
	if g.s.options.ModelNotice != "" && title == g.s.options.ModelNotice {
		e.Note = chattransport.NoteModel
	}
	g.closeText(&g.own)
	g.event(g.turn(), e)
}

// retrying says that the agent tries a request again. The same words are not
// said twice in one turn.
func (g *generation) retrying(raw json.RawMessage) {
	var in struct {
		Error struct {
			Message string `json:"message"`
			Retry   bool   `json:"willRetry"`
		} `json:"error"`
	}
	if absent(raw) || json.Unmarshal(raw, &in) != nil || !in.Error.Retry {
		return
	}
	why := chattransport.OneLine(in.Error.Message, maxNotice)
	if why == "" || why == g.retry {
		return
	}
	g.retry = why
	e := chattransport.Event{Kind: chattransport.EventError, IsError: true, Text: fmt.Sprintf("%s tries again: %s", g.s.options.Name, why)}
	e.Note = chattransport.NoteRetry
	g.closeText(&g.own)
	g.event(g.turn(), e)
}

// compactions follows the shortening of the conversation, which is shown as a
// call with a beginning and an end.
func (g *generation) compactions(raw json.RawMessage) {
	var in struct {
		ID     string `json:"compactionId"`
		Status string `json:"status"`
		Error  any    `json:"error"`
	}
	if json.Unmarshal(raw, &in) != nil || in.ID == "" {
		return
	}
	why, _ := in.Error.(string)
	turn, open := g.turn(), slices.Contains(g.compacting, in.ID)
	switch in.Status {
	case "in_progress":
		if !open && turn != "" {
			g.compacting = append(g.compacting, in.ID)
			g.closeText(&g.own)
			g.event(turn, chattransport.Event{Kind: chattransport.EventToolUse, ToolID: in.ID, ToolName: "compact",
				EventRecord: chattransport.EventRecord{Note: chattransport.NoteCompacted}})
		}
	case "completed", "failed", "cancelled":
		if open {
			g.compactionOver(turn, in.ID, in.Status, why)
		} else if in.Status != "cancelled" && !slices.Contains(g.compacted, in.ID) {
			g.compactedSaid(in.Status, why) // its beginning was not told
		}
		if !slices.Contains(g.compacted, in.ID) {
			g.compacted = append(g.compacted, in.ID) // the end can be told twice
			if len(g.compacted) > maxTools {
				g.compacted = g.compacted[1:]
			}
		}
	}
}

func (g *generation) compactionOver(turn chattransport.TurnID, id, status, why string) {
	g.compacting = slices.DeleteFunc(g.compacting, func(open string) bool { return open == id })
	e := chattransport.Event{Kind: chattransport.EventToolResult, ToolID: id, IsError: status != "completed"}
	if e.IsError {
		if e.Text = status; strings.TrimSpace(why) != "" {
			e.Text += ": " + chattransport.OneLine(why, maxFailure)
		}
	}
	g.event(turn, e)
}

func (g *generation) repeating() bool {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return g.replays
}
