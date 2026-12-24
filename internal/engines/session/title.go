package session

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/mask"
)

// The tool of a server that a call uses, without the server's name, and its arguments;
// "" when it is not one of that server. It is only for a title: who may use a tool
// without a question is decided by kind.own.

func claudeUse(server string, o *tool) (string, any) {
	if !claudeTool(server, o) {
		return "", nil
	}
	return strings.TrimPrefix(o.name, claudePrefix(server)), o.input
}

func codexUse(server string, o *tool) (string, any) {
	name, _ := o.input["tool"].(string)
	if server == "" || o.input["server"] != codexName(server) {
		return "", nil
	}
	return name, o.input["arguments"]
}

func antigravityUse(server string, o *tool) (string, any) {
	if !antigravityTool(server, o) {
		return "", nil
	}
	return strings.TrimPrefix(o.name, "mcp_"+server+"_"), o.input
}

// titled is the title that Marshal has for the use of a tool of its servers, or "". With
// whole it can say what the tool is used on.
func (s *Session) titled(o *tool, whole bool) string {
	if s.order.ToolTitle == nil {
		return ""
	}
	for _, server := range s.order.Servers {
		name, input := s.kind.uses(server.Name, o)
		if name == "" {
			continue
		}
		var arguments []byte
		if whole && input != nil {
			arguments, _ = json.Marshal(input)
		}
		if title := plain(mask.Secrets(s.order.ToolTitle(server.Name, name, arguments)), 160); title != "" {
			return title
		}
	}
	return ""
}

// words is the title of a call on the screen.
func (s *Session) words(o *tool) string {
	return first(s.titled(o, true), o.words(s.order.Folder))
}

// titleWait is how long a call is held back at most, so that its title can say more.
const titleWait = 2 * time.Second

// named reports whether the title of a call says what the tool is used on. It is shown
// only once, and the input can still be on its way. Some titles never say more than what
// the tool does, so after a moment such a call is shown as it is.
func (s *Session) named(t *turn, o *tool) bool {
	if o.shown {
		return true
	}
	if title := s.titled(o, true); title == "" || title != s.titled(o, false) {
		return true
	}
	if !o.waits {
		o.waits, o.began = true, time.Now() // it runs from now on, shown or not
		time.AfterFunc(titleWait, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if !o.shown && !t.over && !t.stopped {
				s.show(t)
			}
		})
	}
	return false
}
