package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// A window that is attached to a Marshal host has no work of its own. What the
// owner types there is carried out by the host, so that it does the same as in a
// window that holds the work. commandPlaces says for every command where it runs;
// a command without a place is refused, never guessed.

type commandPlace uint8

const (
	// runsHere only shows something, or opens something in this terminal.
	runsHere commandPlace = iota + 1
	// runsInHost changes or controls the work, or reads what only the host has.
	runsInHost
)

// commandPlaces is every command of Handle. A name of two words is a verb whose
// place differs from its command's.
var commandPlaces = map[string]commandPlace{
	"help": runsHere, "?": runsHere, "quit": runsHere, "exit": runsHere,
	"view": runsHere, "focus": runsHere, "takeover": runsHere, "take-over": runsHere,
	"update": runsHere, "report": runsHere, "diff": runsHere, "notify": runsHere,
	"doctor": runsHere, "verification": runsHere, "review": runsHere, "inspect": runsHere,
	"agents": runsHere, "roster": runsHere, "claims": runsHere, "evidence": runsHere,
	"export": runsHere, "sessions": runsHere, "models": runsHere, "task-model": runsHere,
	"mcp": runsHere, "plugin": runsHere, "plugins": runsHere, "fork": runsHere,
	"search": runsHere, "features": runsHere, "skills": runsHere, "skill": runsHere,
	"login": runsHere, "logout": runsHere,
	"codex": runsHere, "claude": runsHere, "opencode": runsHere, "agy": runsHere, "antigravity": runsHere,

	"codex exec": runsInHost, "codex run": runsInHost, "codex dispatch": runsInHost, "codex apply": runsInHost,
	"claude exec": runsInHost, "claude run": runsInHost, "claude dispatch": runsInHost,

	"goal": runsInHost, "status": runsInHost, "approve": runsInHost, "reject": runsInHost,
	"approvals": runsInHost, "approval": runsInHost, "route": runsInHost, "why": runsInHost,
	"msg": runsInHost, "say": runsInHost, "handoff": runsInHost,
	"checkpoint": runsInHost, "rollback": runsInHost, "backup": runsInHost, "store": runsInHost,
	"pause": runsInHost, "resume": runsInHost, "cancel": runsInHost, "stop": runsInHost, "continue": runsInHost,
	"tasks": runsInHost, "task": runsInHost, "policy": runsInHost, "egress": runsInHost,
	"permission": runsInHost, "provider": runsInHost, "providers": runsInHost, "harness": runsInHost,
	"model": runsInHost, "effort": runsInHost, "apply": runsInHost,
	"alignment": runsHere, "alignment resolve": runsInHost,
	"memory": runsInHost,

	"marshal": runsInHost, "marshal help": runsHere, "marshal web": runsHere, "marshal chat": runsHere,
}

// commandPlaceOf is where line runs and the name it goes by. known is false for
// words that are no command: the answer to them is the same everywhere.
func commandPlaceOf(line string) (name string, place commandPlace, known bool) {
	words := strings.Fields(line)
	if len(words) == 0 {
		return "", 0, false
	}
	first := strings.ToLower(words[0])
	name = strings.TrimPrefix(first, "/")
	if name == first && name != "continue" {
		return "", 0, false
	}
	if place = commandPlaces[name]; place == 0 {
		return name, 0, false
	}
	bare := len(words) == 1
	switch name {
	case "memory":
		if bare {
			return name, runsHere, true // opens the Memory view
		}
	case "resume":
		// A conversation of a provider opens in this terminal; the work goes on
		// where it is.
		if !bare && !strings.EqualFold(words[1], "all") && !strings.HasPrefix(words[1], "run:") {
			return name, runsHere, true
		}
	case "marshal":
		// "/marshal web app for X" is a goal: only the exact words open the Board.
		if !bare && strings.EqualFold(words[1], "web") && !(len(words) == 2 || len(words) == 3 && words[2] == "copy") {
			return name, place, true
		}
		// Without a name the settings are a list in this terminal, read from the
		// project's store. A change goes to the host.
		if len(words) == 2 && strings.EqualFold(words[1], "settings") {
			return "marshal settings", runsHere, true
		}
	}
	if !bare {
		verb := name + " " + strings.ToLower(words[1])
		if own := commandPlaces[verb]; own != 0 {
			return verb, own, true
		}
	}
	return name, place, true
}

// hostCommand is one owner command on its way to the host.
type hostCommand struct {
	Line    string `json:",omitempty"`
	Source  string `json:",omitempty"`
	Session string
	// Pressed is when the owner gave it. A host that started later cannot know
	// whether the one before it carried the command out.
	Pressed time.Time
	Bound   *hostCommandBinding `json:",omitempty"`
	// Card is a press on a card instead of a command.
	Card    *hostCardPress       `json:",omitempty"`
	Restart *modelRestartRequest `json:",omitempty"`
	// Cancels names the request that Ctrl+C withdraws.
	Cancels string `json:",omitempty"`
}

// hostCommandBinding is what the owner had in view when the command was given.
// The host refuses the command when that is no longer so.
type hostCommandBinding struct {
	Continue                 bool   `json:",omitempty"`
	Decision, Pause          string `json:",omitempty"`
	PausedRun                string `json:",omitempty"`
	Plan                     string `json:",omitempty"`
	PlanVersion              int64  `json:",omitempty"`
	FinalRun, FinalPause     string `json:",omitempty"`
	Safety                   string `json:",omitempty"`
	DeliverAnyway            bool   `json:",omitempty"`
	ResumeAmendment, Browser bool   `json:",omitempty"`
	AmendmentRun             string `json:",omitempty"`
}

func bindingOf(ctx context.Context) *hostCommandBinding {
	b := hostCommandBinding{}
	if t, ok := ctx.Value(boardContinueKey{}).(boardContinueTarget); ok {
		b.Continue, b.Decision, b.Pause = true, t.decision, t.pause
	}
	b.PausedRun, _ = ctx.Value(pausedRunKey{}).(string)
	if p, ok := ctx.Value(amendedPlanKey{}).(control.MarshalUsePlan); ok {
		b.Plan, b.PlanVersion = p.PlanID, p.PlanVersion
	}
	if t, ok := ctx.Value(finalCheckContinueKey{}).(finalCheckTarget); ok {
		b.FinalRun, b.FinalPause = t.runID, t.pauseBinding
	}
	b.Safety, _ = ctx.Value(safetyContinueKey{}).(string)
	b.DeliverAnyway, _ = ctx.Value(deliverAnywayKey{}).(bool)
	b.AmendmentRun, b.ResumeAmendment = ctx.Value(resumeAmendmentKey{}).(string)
	if b == (hostCommandBinding{}) {
		return nil
	}
	return &b
}

func (b *hostCommandBinding) apply(ctx context.Context) context.Context {
	if b == nil {
		return ctx
	}
	if b.Continue {
		ctx = context.WithValue(ctx, boardContinueKey{}, boardContinueTarget{decision: b.Decision, pause: b.Pause})
	}
	if b.PausedRun != "" {
		ctx = context.WithValue(ctx, pausedRunKey{}, b.PausedRun)
	}
	if b.Plan != "" {
		ctx = context.WithValue(ctx, amendedPlanKey{}, control.MarshalUsePlan{PlanID: b.Plan, PlanVersion: b.PlanVersion})
	}
	if b.FinalRun != "" || b.FinalPause != "" {
		ctx = context.WithValue(ctx, finalCheckContinueKey{}, finalCheckTarget{runID: b.FinalRun, pauseBinding: b.FinalPause})
	}
	if b.Safety != "" {
		ctx = context.WithValue(ctx, safetyContinueKey{}, b.Safety)
	}
	if b.DeliverAnyway {
		ctx = context.WithValue(ctx, deliverAnywayKey{}, true)
	}
	if b.ResumeAmendment {
		ctx = context.WithValue(ctx, resumeAmendmentKey{}, b.AmendmentRun)
	}
	return ctx
}

var (
	errHostTakesNoCommands = plainSentence("This window is attached to a Marshal host that takes no commands from it. Nothing was run. Give the command in the window that runs the work.", nil)
	errHostCommandUnknown  = plainSentence("Marshal's host did not answer, so it is not known whether this was done. Look at the Board before you try again.", nil)
)

// inHost carries out line in the host when that is its place. handled is false
// when this window runs it itself.
func (h *CommandHandler) inHost(ctx context.Context, line string) (answer string, err error, handled bool) {
	w := h.ws
	// What the Marshal proposes is decided by the Board that has the work.
	// A window of another session has goals of its own: it plans them through the
	// host with its own session, and the host's Board cannot speak for it.
	if w == nil || !w.attachedWindow() || w.sessionID != hostSession || isAutomaticProposalContext(ctx) {
		return "", nil, false
	}
	name, place, known := commandPlaceOf(line)
	if !known {
		if w.knownCommand("/" + name) {
			return "", plainSentence("/"+name+" cannot be run from this window. Nothing was run. Give it in the window that runs the work.", nil), true
		}
		return "", nil, false
	}
	if place == runsHere {
		return "", nil, false
	}
	ctx = w.stampCommandSource(ctx)
	answer, err = w.askHost(ctx, name, hostCommand{Line: line, Source: commandSourceOf(ctx), Bound: bindingOf(ctx)})
	if errors.Is(err, control.ErrNoSessionOperations) {
		// The project is held by a plain window or by a host of an earlier
		// version. Nothing was run there, and this window does what it can.
		return "", nil, false
	}
	if err == nil && (name == "marshal" || name == "provider") {
		// The host saved it: the card goes and the engine shows at once.
		w.picker.selectionMu.Lock()
		if words := strings.Fields(line); len(words) > 2 && strings.EqualFold(words[1], "model") {
			w.askPlanner(plannerQuestion{}) // also when the owner keeps the engine that was asked about
		}
		w.noteSavedPlanner(w.providerRoot())
		w.picker.selectionMu.Unlock()
	}
	if err == nil && name == "harness" {
		w.engineChecked()
	}
	if err == nil && strings.EqualFold(strings.Join(strings.Fields(line), " "), "/marshal architecture") {
		// The host has the review ready; the browser of this terminal shows it.
		w.openManualReviewBrowser(ctx, w.marshalSession(), "")
	}
	return answer, err, true
}

// Handing a command over takes as long as the command. The host answers within
// half a minute or not at all, so the window asks again under the same ID until
// the command has ended.
const hostAskAgain = 300 * time.Millisecond

// hostSilence is how long the host may be out of reach before the window says
// that it does not know what happened.
var hostSilence = 20 * time.Second

func (w *Workspace) askHost(ctx context.Context, name string, c hostCommand) (string, error) {
	sessions, ok := w.executionClient.(control.SessionClient)
	if !ok || w.runtime == nil {
		return "", errHostTakesNoCommands
	}
	c.Session, c.Pressed = w.sessionID, time.Now()
	input, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	if len(input) > control.MaxOwnerCommandInput {
		return "", plainSentence("This is too long for one command. Nothing was run.", nil)
	}
	command := control.SessionCommand{RequestID: uuid.NewString(), ProjectID: w.runtime.ProjectIdentity(),
		Operation: control.OwnerCommand{Client: w.clientRef(), Command: control.Ref(name), Input: input}}
	// The two minutes of a command in this window are the host's to keep. Only
	// Ctrl+C withdraws the command; a closed window leaves it running.
	asking, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	defer context.AfterFunc(ctx, func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return
		}
		if w.workers.context().Err() == nil {
			w.withdrawFromHost(sessions, command.RequestID)
		}
		stop()
	})()
	defer context.AfterFunc(w.workers.context(), stop)()
	var silent time.Time
	delivered := false // the host may have the command
	for {
		reply, err := sessions.SessionOperation(asking, command)
		switch {
		case err == nil && reply.State != control.Accepted && reply.Command != nil:
			text := string(reply.Command.Text)
			switch reply.Command.Status {
			case app.OwnerCommandDone:
				return text, nil
			case app.OwnerCommandLost:
				return "", errHostCommandUnknown
			}
			return "", plainSentence(text, nil)
		case err == nil:
			silent, delivered = time.Time{}, true
		case asking.Err() != nil:
			return "", ctx.Err()
		case errors.Is(err, control.ErrNoSessionOperations):
			if delivered {
				return "", errHostCommandUnknown
			}
			return "", err
		case !errors.Is(err, api.ErrRuntimeNotRunning) && webboard.ConversationRefused(err):
			// A host that does not answer has refused nothing: it is asked
			// again, or the one that takes its place is.
			return "", err
		case silent.IsZero():
			silent = time.Now()
		case time.Since(silent) > hostSilence:
			return "", errHostCommandUnknown
		}
		delivered = delivered || err != nil && !errors.Is(err, api.ErrNotSent)
		select {
		case <-asking.Done():
			if ctx.Err() == nil {
				return "", context.Canceled
			}
			return "", ctx.Err()
		case <-time.After(hostAskAgain):
		}
	}
}

// withdrawFromHost is Ctrl+C for a command that runs in the host.
func (w *Workspace) withdrawFromHost(sessions control.SessionClient, request string) {
	input, err := json.Marshal(hostCommand{Session: w.sessionID, Pressed: time.Now(), Cancels: request})
	if err != nil {
		return
	}
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, _ = sessions.SessionOperation(ctx, control.SessionCommand{RequestID: uuid.NewString(), ProjectID: w.runtime.ProjectIdentity(),
			Operation: control.OwnerCommand{Client: w.clientRef(), Command: hostCancelName, Input: input}})
	})
}

// clientRef names this window to the host, so that a question asked here is not
// confirmed from another one.
func (w *Workspace) clientRef() control.Ref {
	w.hostClientOnce.Do(func() { w.hostClient = control.Ref(uuid.NewString()) })
	return w.hostClient
}
