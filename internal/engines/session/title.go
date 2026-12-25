package session

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/antigravity"
	"github.com/Zen1th53/marshal/internal/engines/session/claude"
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
	_, tool, arguments := antigravity.Used(o.input)
	return tool, arguments
}

// claudeFile is the title of a step with a file in which Claude Code keeps its plans. Where
// that lies says nothing to the user.
func claudeFile(env []string, kind, path string) string {
	if !claude.OwnPlan(env, path) {
		return ""
	}
	return map[string]string{"edit": "Write down the plan", "read": "Read the plan"}[kind]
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
	if title := s.titled(o, true); title != "" {
		return title
	}
	if path := o.path(); path != "" && s.kind.ownFile != nil {
		if title := s.kind.ownFile(s.order.Env, o.kind, path); title != "" {
			// The question for a yes shows a plan; anything else can be read in its step.
			o.private = s.kind.wantsYes == nil || s.kind.wantsYes(path, o.input)
			return title
		}
	}
	return o.words(s.order.Folder, s.kind.plain)
}

// titleWait is how long a call is held back at most, so that its first title says more. It
// is too short to be noticed: a call that is shown before gets its better title later.
const titleWait = 150 * time.Millisecond

// whole reports whether the title of a call says what the tool is used on, as far as the
// title is Marshal's own. The input can still be on its way; some never say more.
func (s *Session) whole(o *tool) bool {
	title := s.titled(o, true)
	return title == "" || title != s.titled(o, false)
}

// named reports whether a call can be shown with its last title. One that cannot is shown
// after a moment as it is.
func (s *Session) named(t *turn, o *tool) bool {
	if o.shown {
		return true
	}
	if s.whole(o) {
		return true
	}
	if !o.waits {
		o.waits, o.began = true, time.Now() // it runs from now on, shown or not
	}
	return false
}

// showSoon shows a call after a moment, whatever is known of it then.
func (s *Session) showSoon(t *turn, o *tool) {
	time.AfterFunc(titleWait, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !o.shown && !t.over && !t.stopped {
			s.showTo(t, o)
		}
	})
}
