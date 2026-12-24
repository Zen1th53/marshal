package sections

import (
	"io/fs"
	"time"

	"github.com/Zen1th53/marshal/internal/web/sections/activity"
	"github.com/Zen1th53/marshal/internal/web/sections/architecture"
	"github.com/Zen1th53/marshal/internal/web/sections/conversation"
	"github.com/Zen1th53/marshal/internal/web/sections/limits"
	"github.com/Zen1th53/marshal/internal/web/sections/logs"
	"github.com/Zen1th53/marshal/internal/web/sections/memory"
	"github.com/Zen1th53/marshal/internal/web/sections/questions"
	"github.com/Zen1th53/marshal/internal/web/sections/report"
	"github.com/Zen1th53/marshal/internal/web/sections/runs"
	"github.com/Zen1th53/marshal/internal/web/sections/settings"
	"github.com/Zen1th53/marshal/internal/web/sections/tasks"
	"github.com/Zen1th53/marshal/internal/web/sections/team"
)

// What the conversation needs and speaks, under the names the head passes up.
type (
	Needs     = conversation.Needs
	Message   = conversation.Message
	File      = conversation.File
	EventKind = conversation.EventKind
	Event     = conversation.Event
	Activity  = conversation.Activity
	Question  = conversation.Question
	Choice    = conversation.Choice
	Facts     = conversation.Facts
	Summary   = conversation.Summary
	Found     = conversation.Found
	Turn      = conversation.Turn
	Part      = conversation.Part
	Engine    = conversation.Engine
	Model     = conversation.Model
	Effort    = conversation.Effort
	Project   = conversation.Project
	Button    = conversation.Button
)

// The kinds of events.
const (
	TextPiece    = conversation.TextPiece
	Thinking     = conversation.Thinking
	ActivityStep = conversation.ActivityStep
	Asked        = conversation.Asked
	Finished     = conversation.Finished
	Failed       = conversation.Failed

	Progress         = conversation.Progress
	FailedWithButton = conversation.FailedWithButton
	ContextFigure    = conversation.ContextFigure
)

// The states of an Activity and of a kept Turn.
const (
	ActivityStarted = conversation.ActivityStarted
	ActivityDone    = conversation.ActivityDone
	ActivityFailed  = conversation.ActivityFailed

	TurnRunning  = conversation.TurnRunning
	TurnFinished = conversation.TurnFinished
	TurnStopped  = conversation.TurnStopped
	TurnFailed   = conversation.TurnFailed
)

// Pages are all sections of one open Web window.
type Pages struct {
	chat *conversation.Chat
}

// New makes the pages.
func New(needs Needs) *Pages { return &Pages{chat: conversation.New(needs)} }

// Begin starts them. changed is called whenever there is something new to draw.
func (p *Pages) Begin(changed func()) { p.chat.Begin(changed) }

// Close stops every reply.
func (p *Pages) Close() { p.chat.Close() }

// Files are the page files of all sections.
func (p *Pages) Files() []fs.FS {
	return []fs.FS{
		conversation.Files(), questions.Files(), runs.Files(), tasks.Files(), architecture.Files(),
		memory.Files(), team.Files(), activity.Files(), logs.Files(), limits.Files(), settings.Files(), report.Files(),
	}
}

// Card names what the buttons on the page belong to.
func (p *Pages) Card() string { return p.chat.Card() }

// Say sends a message, Decide answers a question. Both return why they did not.
func (p *Pages) Say(text string) (why string)           { return p.chat.Say(text) }
func (p *Pages) Decide(card, value string) (why string) { return p.chat.Decide(card, value) }

// Talk answers the conversation's own requests.
func (p *Pages) Talk(part string, body []byte) any { return p.chat.Talk(part, body) }

// Picture keeps a picture for the next message.
func (p *Pages) Picture(kind, name string, body []byte) any {
	return p.chat.Picture(kind, name, body)
}

type fields = map[string]any

// Frame is everything the page draws. The sections beside the conversation have
// nothing to tell yet: each of them gets its empty part and says so itself.
func (p *Pages) Frame(sign func(card, action string) string, sayMax int) any {
	frame := p.chat.Draw(sign, sayMax)
	folder, engines := frame["folder"], frame["engines"]
	delete(frame, "folder")
	delete(frame, "engines")
	none := []any{}
	rest := fields{
		"v": 1, "now": time.Now().UTC().Format(time.RFC3339Nano), "screen": "ready",
		"settings":        fields{"revision": 0, "rows": none, "changes": none, "engines": engines},
		"settingsActions": fields{"projectId": folder, "capabilities": none},
		"plan":            fields{"stages": none, "total": 0, "done": 0},
		"lanes":           fields{"items": none},
		"steps":           fields{"items": none},
		"system":          fields{},
		"tasks":           none, "limits": none, "workers": none, "approvals": none,
		"requests": none, "activity": none, "keys": none,
		"paused": nil, "waiting": nil,
	}
	for name, empty := range rest {
		frame[name] = empty
	}
	return frame
}

// Read answers the sections that are read on their own. A nil value means that
// there is nothing yet.
func (p *Pages) Read(path string) (value any, found bool) {
	switch path {
	case "/api/architecture":
		return nil, true
	case "/api/memory":
		return fields{"entries": []any{}, "counts": fields{"total": 0}}, true
	}
	return nil, false
}
