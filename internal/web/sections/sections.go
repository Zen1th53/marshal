package sections

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/web/sections/activity"
	"github.com/Zen1th53/marshal/internal/web/sections/architecture"
	"github.com/Zen1th53/marshal/internal/web/sections/auto"
	"github.com/Zen1th53/marshal/internal/web/sections/box"
	"github.com/Zen1th53/marshal/internal/web/sections/computer"
	"github.com/Zen1th53/marshal/internal/web/sections/conversation"
	"github.com/Zen1th53/marshal/internal/web/sections/copies"
	"github.com/Zen1th53/marshal/internal/web/sections/guide"
	"github.com/Zen1th53/marshal/internal/web/sections/limits"
	"github.com/Zen1th53/marshal/internal/web/sections/logs"
	"github.com/Zen1th53/marshal/internal/web/sections/memory"
	"github.com/Zen1th53/marshal/internal/web/sections/questions"
	"github.com/Zen1th53/marshal/internal/web/sections/report"
	"github.com/Zen1th53/marshal/internal/web/sections/security"
	"github.com/Zen1th53/marshal/internal/web/sections/settings"
	"github.com/Zen1th53/marshal/internal/web/sections/tasks"
	"github.com/Zen1th53/marshal/internal/web/sections/team"
	"github.com/Zen1th53/marshal/internal/web/sections/tree"
)

// What the conversation needs and speaks, under the names the head passes up.
type (
	Message    = conversation.Message
	File       = conversation.File
	EventKind  = conversation.EventKind
	Event      = conversation.Event
	Activity   = conversation.Activity
	Question   = conversation.Question
	Choice     = conversation.Choice
	Facts      = conversation.Facts
	Summary    = conversation.Summary
	Found      = conversation.Found
	Turn       = conversation.Turn
	Part       = conversation.Part
	Engine     = conversation.Engine
	Model      = conversation.Model
	Effort     = conversation.Effort
	Mode       = conversation.Mode
	Project    = conversation.Project
	Button     = conversation.Button
	Waiting    = conversation.Waiting
	Command    = conversation.Command
	Queue      = conversation.Queue
	Queued     = conversation.Queued
	CutOff     = conversation.CutOff
	Copied     = conversation.Copied
	GoesOn     = conversation.GoesOn
	Talk       = conversation.Talk
	AddedWords = conversation.AddedWords
	SignIn     = conversation.SignIn
	Step       = conversation.Step
	Quiet      = conversation.Quiet
	ModeMoved  = conversation.ModeMoved
	Two        = conversation.Two
	Voice      = conversation.Voice
	Who        = conversation.Who
	Advising   = conversation.Advising

	Exchange       = conversation.Exchange
	ExchangeKind   = conversation.ExchangeKind
	ExchangeResult = conversation.ExchangeResult

	Notice      = conversation.Notice
	NoticePlace = conversation.NoticePlace
)

// Where the button of a Notice leads.
const (
	ToBranches = conversation.ToBranches
	ToTasks    = conversation.ToTasks
	ToMemory   = conversation.ToMemory
	ToSettings = conversation.ToSettings
)

// To which of two models a message goes.
const (
	Both       = conversation.Both
	OnlyLead   = conversation.OnlyLead
	OnlySecond = conversation.OnlySecond
)

// What two models say to each other: what an Exchange is, and how it ended.
const (
	ExchangeGuidance   = conversation.ExchangeGuidance
	ExchangeToAdviser  = conversation.ExchangeToAdviser
	ExchangeAnswer     = conversation.ExchangeAnswer
	ExchangeLook       = conversation.ExchangeLook
	ExchangeRepair     = conversation.ExchangeRepair
	ExchangeSecondLook = conversation.ExchangeSecondLook
	ExchangeDirect     = conversation.ExchangeDirect

	ResultGiven        = conversation.ResultGiven
	ResultNothingToAdd = conversation.ResultNothingToAdd
	ResultAnswered     = conversation.ResultAnswered
	ResultAgreed       = conversation.ResultAgreed
	ResultObjected     = conversation.ResultObjected
	ResultNoVerdict    = conversation.ResultNoVerdict
	ResultNotReached   = conversation.ResultNotReached
	ResultStopped      = conversation.ResultStopped
	ResultAsked        = conversation.ResultAsked
	ResultWentOn       = conversation.ResultWentOn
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
	Answered         = conversation.Answered
	Note             = conversation.Note
	ModeChanged      = conversation.ModeChanged
	CommandsTold     = conversation.CommandsTold
	Added            = conversation.Added
	StepsTold        = conversation.StepsTold
	TriesAgain       = conversation.TriesAgain
	CommandQuiet     = conversation.CommandQuiet
	WrittenAnew      = conversation.WrittenAnew
	Exchanged        = conversation.Exchanged
)

// The states of an Activity and of a kept Turn.
const (
	ActivityStarted = conversation.ActivityStarted
	ActivityDone    = conversation.ActivityDone
	ActivityFailed  = conversation.ActivityFailed
	StepWaiting     = conversation.StepWaiting

	TurnRunning  = conversation.TurnRunning
	TurnFinished = conversation.TurnFinished
	TurnStopped  = conversation.TurnStopped
	TurnFailed   = conversation.TurnFailed
)

// Needs is what the Web window needs from outside, by section. A section whose
// needs are not set says that it has nothing yet.
type Needs struct {
	PreviousSession string // returned by Restarting, only for the next start
	// Close asks Marshal to end its window lifetime. It must return without
	// waiting for the Web server to stop. Busy includes work in other windows.
	Close func()
	Busy  func() bool

	Conversation conversation.Needs
	Settings     settings.Needs
	Work         tasks.Needs
	Map          architecture.Needs
	Tree         tree.Needs
	Memory       memory.Needs
	Install      report.Needs
	Logs         logs.Needs
	Limits       limits.Needs
	Team         team.Needs
	Computer     computer.Needs
	Copies       copies.Needs
	Browsers     Browsers
}

// Browsers keeps which browsers have had the page, and its port, so that an open
// page works again after Marshal was started anew. It is one small record for the
// project, without a secret in it. Both may be nil: then such a page asks for a
// new link.
type Browsers struct {
	// Kept gives back what Keep was given last; nothing when there is none.
	Kept func() ([]byte, error)
	Keep func([]byte) error
}

// Complete reports whether a conversation can be held at all.
func (n Needs) Complete() bool {
	c := n.Conversation
	return c.Send != nil && c.Answer != nil && (c.Stop != nil || c.StopTurn != nil) && c.Conversations != nil && c.Open != nil &&
		c.Search != nil && c.Rename != nil && c.Delete != nil && c.Engines != nil && c.Project != nil && c.Queue != nil
}

// page is a section beside the conversation. Frame never waits for anything
// outside: a section reads beside the page and tells when it has something new.
type page interface {
	Begin(ctx context.Context, changed func())
	Wait()
	Frame() any
	Read(ask func(string) string) any
	Do(action string, body json.RawMessage) any
}

// Pages are all sections of one open Web window.
type Pages struct {
	chat     *conversation.Chat
	settings *settings.Page
	work     *tasks.Page
	plan     *architecture.Page
	memory   *memory.Page
	install  *report.Page
	logs     *logs.Page
	limits   *limits.Page
	team     *team.Page
	computer *computer.Page
	copies   *copies.Page
	places   map[string]page
	quit     func()
	busy     func() bool

	ctx context.Context
	end context.CancelFunc
}

// New makes the pages.
func New(needs Needs) *Pages {
	p := &Pages{busy: needs.Busy, chat: conversation.New(needs.Conversation), settings: settings.New(needs.Settings), memory: memory.New(needs.Memory),
		install: report.New(needs.Install), logs: logs.New(needs.Logs),
		limits: limits.New(needs.Limits), team: team.New(needs.Team), computer: computer.New(needs.Computer)}
	if needs.Close != nil {
		p.quit = sync.OnceFunc(needs.Close)
	}
	if accept := needs.Work.Accept; accept != nil {
		needs.Work.Accept = func(ctx context.Context, run, conversation, decision string) (tasks.Delivery, error) {
			d, err := accept(ctx, run, conversation, decision)
			if err == nil && conversation != "" {
				p.chat.RefreshRemarks(conversation)
			}
			return d, err
		}
	}
	p.work = tasks.New(needs.Work, func() tasks.With {
		engine, model, effort := p.chat.Leads()
		return tasks.With{Engine: engine, Model: model, Effort: effort}
	})
	p.work.Modes(func() map[string]tasks.Modes {
		all := map[string]tasks.Modes{}
		for engine, m := range p.chat.StartModes() {
			one := tasks.Modes{Set: m.Set, Now: cmp.Or(m.Set, m.Own), Options: []tasks.Mode{}}
			for _, o := range m.Modes {
				one.Options = append(one.Options, tasks.Mode{ID: o.ID, Name: o.Name})
			}
			all[engine] = one
		}
		return all
	}, p.chat.LookAtStartModes)
	p.work.Paths(needs.Conversation.Files)
	p.work.Conversation(p.chat.Kept)
	p.chat.SignsIn(func(in conversation.SignIn) (conversation.Signing, bool) {
		s, offered := p.team.Signing(in.Engine, in.Account)
		return conversation.Signing(s), offered
	})
	around := architecture.Around{Pointed: p.chat.About, Say: p.chat.SayBeside, Said: func() any { return p.chat.Besides() }}
	if needs.Work.Build != nil {
		around.Order = func(title, do string, who architecture.Builder) any {
			return p.work.Order(title, do, tasks.With{Engine: who.Engine, Model: who.Model, Effort: who.Effort})
		}
	}
	around.Leads = func() architecture.Builder {
		engine, model, effort := p.chat.Leads()
		return architecture.Builder{Engine: engine, Model: model, Effort: effort}
	}
	p.plan = architecture.New(needs.Map, around)
	runs := func() bool {
		jobs, _ := p.work.Running()
		return jobs > 0 || p.chat.Replies()
	}
	p.copies = copies.New(needs.Copies, runs)
	p.install.Busy(runs)
	p.places = map[string]page{"settings": p.settings, "work": p.work, "map": p.plan, "memory": p.memory, "install": p.install, "logs": p.logs,
		"limits": p.limits, "team": p.team, "computer": p.computer, "copies": p.copies}
	if needs.Tree.Watch != nil && needs.Tree.Act != nil {
		p.places["tree"] = tree.New(needs.Tree, p.chat.Leads)
	}
	p.ctx, p.end = context.WithCancel(context.Background())
	return p
}

// Begin starts them. changed is called whenever there is something new to draw.
func (p *Pages) Begin(changed func()) {
	// An engine proposes memories and writes to the journal through its own tools.
	p.chat.AfterReply(func() {
		p.memory.Again()
		p.work.Again()
		p.logs.Look()
		p.limits.Again()
	})
	p.memory.AfterForget(p.chat.Forgotten)
	// At a limit the figures from before it are wrong: they are read again at once.
	p.chat.AtLimit(p.limits.Reached)
	p.work.AtLimit(p.limits.Reached)
	// A reply or a job spends from the limits; a sign-in brings models and limits.
	p.work.AfterJob(p.limits.Again)
	p.team.AfterChange(func() {
		p.install.Check()
		p.chat.Again()
		p.limits.Again()
	})
	p.settings.AfterChange(func() {
		p.chat.Again()
		p.work.Again()
		p.team.Again() // an engine can be switched on or off there
	})
	// What a reply calls has to be there before the first reply.
	first := []string{"limits", "memory", "logs", "work", "install"}
	for _, name := range first {
		p.places[name].Begin(p.ctx, changed)
	}
	p.chat.Begin(changed)
	for name, one := range p.places {
		if !slices.Contains(first, name) {
			one.Begin(p.ctx, changed)
		}
	}
}

// Close stops every reply and every job. A page that asks others to look again ends
// before they are waited for: settings, team, conversation, work, then the rest.
func (p *Pages) Close() {
	p.end()
	p.chat.End()
	p.settings.Wait()
	p.team.Wait()
	p.chat.Close()
	p.work.Wait()
	for _, one := range p.places {
		one.Wait()
	}
}

// Files are the page files of all sections.
func (p *Pages) Files() []fs.FS {
	return []fs.FS{
		conversation.Files(), conversation.PairFiles(), box.Files(), questions.Files(), tasks.Files(), architecture.Files(), tree.Files(),
		memory.Files(), team.Files(), activity.Files(), logs.Files(), limits.Files(), settings.Files(), copies.Files(), report.Files(), guide.Files(),
	}
}

// Card names what the buttons on the page belong to.
func (p *Pages) Card() string { return p.chat.Card() }

// Say sends a message, Decide answers a question. Both return why they did not.
func (p *Pages) Say(card, text string) (why string) { return p.chat.Say(card, text) }
func (p *Pages) Decide(card, value, words string) (why string) {
	return p.chat.Decide(card, value, words)
}

// Talk answers the conversation's own requests.
func (p *Pages) Talk(ctx context.Context, part string, body []byte) any {
	return p.chat.Talk(ctx, part, body)
}

// Attach keeps a file for the next message.
func (p *Pages) Attach(conversation, request, kind, name string, body []byte) any {
	return p.chat.Attach(conversation, request, kind, name, body)
}

// TakeCopy adds a saved copy that comes from a file.
func (p *Pages) TakeCopy(from io.Reader) any { return p.copies.Take(from) }

// Do carries out one press in a section.
func (p *Pages) Do(body []byte) any {
	var q struct{ Section, Action string }
	if json.Unmarshal(body, &q) == nil {
		if q.Section == "window" && p.quit != nil && (q.Action == "close" || q.Action == "stopAndClose") {
			jobs, _ := p.work.Running()
			if q.Action == "close" && (jobs > 0 || p.chat.Replies() || p.plan.Running() || p.busy != nil && p.busy()) {
				return fields{"status": "done", "confirm": true}
			}
			p.quit()
			return fields{"status": "done"}
		}
		if place := p.places[q.Section]; place != nil {
			return place.Do(q.Action, body)
		}
	}

	return fields{"status": "refused", "text": "The request could not be read."}
}

type fields = map[string]any

// Frame is everything the page draws at once.
func (p *Pages) Frame(sign func(card, action string) string, sayMax int) map[string]any {
	frame := p.chat.Draw(sign, sayMax)
	voice := frame["marshal"].(fields)
	engine, _ := voice["provider"].(string)
	model, _ := voice["model"].(string)
	p.limits.For(engine, model)
	engines := frame["engines"]
	delete(frame, "engines")
	places := fields{}
	for name, one := range p.places {
		places[name] = one.Frame()
	}
	// Locked: the frame only names them, so there is nothing to read or to press.
	places["security"], places["auto"] = security.Frame(), auto.Frame()
	now := time.Now()
	console := frame["console"].(fields)
	if leads, _ := frame["marshal"].(fields)["provider"].(string); leads != "" {
		console["status"].(fields)["limits"] = p.limits.Line(leads, now)
		console["status"].(fields)["resets"] = p.limits.Resets(leads, now)
	}
	jobs := p.work.Working()
	if jobs > 0 {
		console["status"].(fields)["workers"] = jobs
	}
	console["status"].(fields)["load"] = p.computer.Summary(jobs)
	steps, asks := p.chat.Record()
	rest := fields{
		"canClose": p.quit != nil, "v": 1, "now": now.UTC().Format(time.RFC3339Nano),
		"places": places, "look": p.settings.Look(),
		"settings": fields{"engines": engines},
		"lanes":    fields{"items": p.work.Lanes(now)},
		"steps":    fields{"items": steps},
		"system":   p.computer.System(),
		"limits":   p.limits.Accounts(now),
		"workers":  p.team.Workers(func(engine string) int { return p.limits.Left(engine, now) }),
		"requests": asks, "activity": p.logs.Activity(), "answering": p.chat.Replies(),
	}
	p.waits(frame, console)
	rest["ended"] = p.ended()
	for name, part := range rest {
		frame[name] = part
	}
	return frame
}

// Read answers the sections that are read on their own. A nil value means that
// there is nothing yet.
func (p *Pages) Read(path string, query url.Values) (value any, found bool) {
	if path == "/api/architecture" {
		return p.plan.Snapshot(), true
	}
	if path == "/api/conversation/output" {
		return p.chat.Output(query.Get("conversation"), query.Get("block")), true
	}
	if name, ok := strings.CutPrefix(path, "/api/places/"); ok && p.places[name] != nil {
		return p.places[name].Read(query.Get), true
	}
	return nil, false
}
