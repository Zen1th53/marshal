package session

import (
	"encoding/json"
	"time"
)

// quietAfter is how long a command prints nothing before the user is told, because it
// may wait for somebody to type something. Order.Quiet can name another time.
const quietAfter = 2 * time.Minute

// plan hands on the engine's own list of what there is to do.
func (s *Session) plan(t *turn, raw json.RawMessage) {
	var in struct {
		Entries []struct {
			Text  string `json:"content"`
			State string `json:"status"`
		} `json:"entries"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	var steps []Step
	for _, e := range in.Entries {
		if text := plain(e.Text, 300); text != "" {
			state := map[string]string{"in_progress": Started, "completed": Done}[e.State]
			steps = append(steps, Step{Text: text, State: first(state, Waiting)})
		}
	}
	t.tell(Event{Kind: Todo, Todos: steps})
}

// watch tells once when a command has been quiet for long. The time in which it waits
// for its yes does not count.
func (s *Session) watch(t *turn, one *tool) {
	if one.command() == "" {
		return
	}
	limit := s.order.Quiet
	if limit == 0 {
		limit = quietAfter
	}
	var look func()
	look = func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if t.over || t.stopped || one.ended {
			return
		}
		from := one.news
		if one.runs.After(from) {
			from = one.runs
		}
		quiet := time.Since(from)
		if one.asked && one.runs.IsZero() {
			quiet = 0
		}
		if quiet < limit {
			time.AfterFunc(limit-quiet, look)
			return
		}
		t.tell(Event{Kind: Quiet, ID: one.id, Text: one.label, Took: quiet})
	}
	time.AfterFunc(limit, look)
}

// Function is something that the engine offers by a name: one of its own functions, a
// skill or a command of the user's.
type Function struct {
	Name, About string
	Asks        string // what it wants to be told besides, or ""
	Text        string // the message that uses it; what it asks for comes after a space
}

func (s *Session) offersFunctions(raw json.RawMessage) {
	var in struct {
		All []struct {
			Name  string `json:"name"`
			About string `json:"description"`
			Input *struct {
				Hint string `json:"hint"`
			} `json:"input"`
		} `json:"availableCommands"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	s.usable = nil
	for _, one := range in.All {
		name := oneLine(one.Name, 100)
		if name == "" || name != one.Name {
			continue
		}
		f := Function{Name: name, About: plain(one.About, 300), Text: "/" + name}
		if name[0] == '$' { // a skill of Codex
			f.Name, f.Text = name[1:], name
		}
		if one.Input != nil {
			f.Asks = plain(one.Input.Hint, 120)
		}
		s.usable = append(s.usable, f)
	}
}

// Functions are those that the engine has told last. It tells them soon after the
// opening.
func (s *Session) Functions() []Function {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Function(nil), s.usable...)
}
