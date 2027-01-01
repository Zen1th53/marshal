package web

import (
	"errors"
	"net/url"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/web/motion"
	"github.com/Zen1th53/marshal/internal/web/sections"
	"github.com/Zen1th53/marshal/internal/web/shell"
)

// What this branch needs from outside, and the words it speaks.
type (
	Needs      = sections.Needs
	Message    = sections.Message
	File       = sections.File
	EventKind  = sections.EventKind
	Event      = sections.Event
	Activity   = sections.Activity
	Question   = sections.Question
	Choice     = sections.Choice
	Facts      = sections.Facts
	Summary    = sections.Summary
	Found      = sections.Found
	Turn       = sections.Turn
	Part       = sections.Part
	Engine     = sections.Engine
	Model      = sections.Model
	Effort     = sections.Effort
	Mode       = sections.Mode
	Project    = sections.Project
	Button     = sections.Button
	Waiting    = sections.Waiting
	Command    = sections.Command
	Queue      = sections.Queue
	Queued     = sections.Queued
	CutOff     = sections.CutOff
	Copied     = sections.Copied
	GoesOn     = sections.GoesOn
	Talk       = sections.Talk
	AddedWords = sections.AddedWords
	SignIn     = sections.SignIn
	Step       = sections.Step
	Quiet      = sections.Quiet
	ModeMoved  = sections.ModeMoved
	Two        = sections.Two
	Voice      = sections.Voice
	Who        = sections.Who
	Advising   = sections.Advising

	Exchange       = sections.Exchange
	ExchangeKind   = sections.ExchangeKind
	ExchangeResult = sections.ExchangeResult

	Notice      = sections.Notice
	NoticePlace = sections.NoticePlace
)

// Where the button of a Notice leads.
const (
	ToBranches = sections.ToBranches
	ToTasks    = sections.ToTasks
	ToMemory   = sections.ToMemory
	ToSettings = sections.ToSettings
)

// To which of two models a message goes.
const (
	Both       = sections.Both
	OnlyLead   = sections.OnlyLead
	OnlySecond = sections.OnlySecond
)

// What two models say to each other: what an Exchange is, and how it ended.
const (
	ExchangeGuidance   = sections.ExchangeGuidance
	ExchangeToAdviser  = sections.ExchangeToAdviser
	ExchangeAnswer     = sections.ExchangeAnswer
	ExchangeLook       = sections.ExchangeLook
	ExchangeRepair     = sections.ExchangeRepair
	ExchangeSecondLook = sections.ExchangeSecondLook
	ExchangeDirect     = sections.ExchangeDirect

	ResultGiven        = sections.ResultGiven
	ResultNothingToAdd = sections.ResultNothingToAdd
	ResultAnswered     = sections.ResultAnswered
	ResultAgreed       = sections.ResultAgreed
	ResultObjected     = sections.ResultObjected
	ResultNoVerdict    = sections.ResultNoVerdict
	ResultNotReached   = sections.ResultNotReached
	ResultStopped      = sections.ResultStopped
	ResultAsked        = sections.ResultAsked
	ResultWentOn       = sections.ResultWentOn
)

// The kinds of events.
const (
	TextPiece    = sections.TextPiece
	Thinking     = sections.Thinking
	ActivityStep = sections.ActivityStep
	Asked        = sections.Asked
	Finished     = sections.Finished
	Failed       = sections.Failed

	Progress         = sections.Progress
	FailedWithButton = sections.FailedWithButton
	ContextFigure    = sections.ContextFigure
	Answered         = sections.Answered
	Note             = sections.Note
	ModeChanged      = sections.ModeChanged
	CommandsTold     = sections.CommandsTold
	Added            = sections.Added
	StepsTold        = sections.StepsTold
	TriesAgain       = sections.TriesAgain
	CommandQuiet     = sections.CommandQuiet
	WrittenAnew      = sections.WrittenAnew
	Exchanged        = sections.Exchanged
)

// The states of an Activity and of a kept Turn.
const (
	ActivityStarted = sections.ActivityStarted
	ActivityDone    = sections.ActivityDone
	ActivityFailed  = sections.ActivityFailed
	StepWaiting     = sections.StepWaiting

	TurnRunning  = sections.TurnRunning
	TurnFinished = sections.TurnFinished
	TurnStopped  = sections.TurnStopped
	TurnFailed   = sections.TurnFailed
)

// Window is the Web window while it is served.
type Window struct {
	restarting atomic.Bool
	server     *shell.Server
	pages      *sections.Pages
}

// Serve starts the Web window on 127.0.0.1. Port 0 takes the one it had before,
// when that is kept (Needs.Browsers), or a free one. It opens no browser: the
// caller opens the address that Link returns.
func (h *Head) Serve(port int, needs Needs) (*Window, error) {
	if !needs.Complete() {
		return nil, errors.New("the Web page is not connected to everything it needs")
	}
	pages := sections.New(needs)
	w := &Window{pages: pages}
	// Stream and refresh responses may arrive in either order.
	var drawing sync.Mutex
	var sequence uint64
	server, err := shell.Start(port, shell.Site{
		PreviousSession: needs.PreviousSession,
		Files:           append(pages.Files(), motion.Files()),
		Frame: func(sign func(card, action string) string) map[string]any {
			drawing.Lock()
			defer drawing.Unlock()
			frame := pages.Frame(sign, shell.SayMax)
			sequence++
			frame["sequence"] = sequence
			if w.restarting.Load() {
				frame["restarting"] = true
			}
			return frame
		},
		Card: pages.Card,
		Act: func(action, card, value, text string) shell.Reply {
			why := ""
			if action == "say" {
				why = pages.Say(card, text)
			} else {
				why = pages.Decide(card, value, text)
			}
			if why != "" {
				return shell.Reply{Status: "refused", Text: why}
			}
			return shell.Reply{Status: "done"}
		},
		Talk:   pages.Talk,
		Attach: pages.Attach,
		Take:   pages.TakeCopy,
		Read: func(path string, query url.Values) (any, bool) {
			value, found := pages.Read(path, query)
			if f, is := value.(sections.CopyFile); is {
				value = shell.Download(f)
			}
			return value, found
		},
		Do:   pages.Do,
		Door: shell.Door(needs.Browsers),
	})
	if err != nil {
		pages.Close()
		return nil, err
	}
	pages.Begin(server.Wake)
	w.server = server
	return w, nil
}

// Restarting announces an accepted restart. Pass the result in PreviousSession
// so a suspended tab that missed the announcement can also reopen.
func (w *Window) Restarting() string {
	w.restarting.Store(true)
	w.server.Wake()
	return w.server.SessionDigest()
}

// Link is the address to open in a browser. It opens one tab, once, within five
// minutes; ask for a new one for every tab.
func (w *Window) Link() (string, error) { return w.server.Link() }

// Removing blocks new orders. If an order or removal is in progress,
// it returns false and the caller must leave Marshal installed.
func (w *Window) Removing() bool { return w.server.Removing() }

// RemovalFailed resumes orders after an unsuccessful removal.
func (w *Window) RemovalFailed() { w.server.RemovalFailed() }

// Removed announces successful removal before shutdown.
func (w *Window) Removed() { w.server.Removed() }

// Closing announces a deliberate shutdown to the open pages before Close.
func (w *Window) Closing() { w.server.Closing() }

// Close stops running replies, ends every open page and frees the port.
func (w *Window) Close() {
	w.server.Close()
	if w.pages != nil {
		w.pages.Close()
	}
}
