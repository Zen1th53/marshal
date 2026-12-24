package tui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// The host's half of client_commands.go: the Board that has the work carries out
// what the owner pressed or typed in an attached window, through the same
// handlers as its own keys, commands and the Web Board.

const (
	hostCancelName control.Ref = "cancel request"
	hostCardName   control.Ref = "card"
)

// confirmations are the questions a command asked and still waits to have
// confirmed. Each window has its own, so that one never confirms the question of
// another.
type confirmations struct {
	// Every lane advances the sequence, so an intervening command cancels a
	// report confirmation without accessing the ordinary lane's report.
	commandSequence atomic.Uint64
	cancelPreview   atomic.Pointer[runCancelPreview]

	goal    atomic.Pointer[pendingGoalCancel]
	closeMu sync.Mutex
	closing string
	closeAt time.Time
}

const maxHostClients = 32

// clientConfirmations keeps the questions of the attached windows, the last used
// one at the end.
type clientConfirmations struct {
	mu    sync.Mutex
	names []control.Ref
	by    map[control.Ref]*confirmations
}

func (c *clientConfirmations) of(client control.Ref) *confirmations {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil {
		c.by = map[control.Ref]*confirmations{}
	}
	if i := slices.Index(c.names, client); i >= 0 {
		c.names = slices.Delete(c.names, i, i+1)
	} else {
		c.by[client] = &confirmations{}
		if len(c.names) == maxHostClients {
			delete(c.by, c.names[0])
			c.names = c.names[1:]
		}
	}
	c.names = append(c.names, client)
	return c.by[client]
}

type hostClientKey struct{}

// askedFromWindow reports whether the owner gave the command in an attached
// window. The host has no browser for it.
func askedFromWindow(ctx context.Context) bool { return ctx.Value(hostClientKey{}) != nil }

// asked is where the questions of ctx's window are kept.
func (h *CommandHandler) asked(ctx context.Context) *confirmations {
	if client, _ := ctx.Value(hostClientKey{}).(control.Ref); client != "" {
		return h.clients.of(client)
	}
	return &h.confirmations
}

func (h *CommandHandler) askGoalCancel(ctx context.Context, p *pendingGoalCancel) {
	if own := h.asked(ctx); own != &h.confirmations {
		own.goal.Store(p)
		return
	}
	h.ws.askGoalCancel(p)
}

func (h *CommandHandler) takeGoalCancel(ctx context.Context) *pendingGoalCancel {
	if own := h.asked(ctx); own != &h.confirmations {
		return own.goal.Swap(nil)
	}
	return h.ws.takeGoalCancel()
}

// armCloseFor is armClose for the window of ctx.
func (w *Workspace) armCloseFor(ctx context.Context, m *marshalSession, runID string, now time.Time) bool {
	own := w.cmd.asked(ctx)
	if own == &w.cmd.confirmations {
		return m.armClose(runID, now)
	}
	own.closeMu.Lock()
	defer own.closeMu.Unlock()
	if own.closing == runID && now.Sub(own.closeAt) <= closeConfirmWindow {
		own.closing = ""
		return true
	}
	own.closing, own.closeAt = runID, now
	return false
}

// hostCommands is what the Board of a host needs to serve attached windows.
type hostCommands struct {
	started time.Time
	mu      sync.Mutex
	running map[string]context.CancelFunc
	// withdrawn are requests whose Ctrl+C came before the command itself.
	withdrawn []string
}

func (r *hostCommands) begin(request string, cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.Contains(r.withdrawn, request) {
		cancel()
	}
	if r.running == nil {
		r.running = map[string]context.CancelFunc{}
	}
	r.running[request] = cancel
}

func (r *hostCommands) end(request string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.running, request)
}

func (r *hostCommands) withdraw(request string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cancel := r.running[request]; cancel != nil {
		cancel()
		return
	}
	if r.withdrawn = append(r.withdrawn, request); len(r.withdrawn) > maxHostClients {
		r.withdrawn = r.withdrawn[1:]
	}
}

func refusedCommand(text string) control.OwnerCommandResult {
	return control.OwnerCommandResult{Status: app.OwnerCommandRefused, Text: control.Text(text)}
}

func doneCommand(text string) control.OwnerCommandResult {
	return control.OwnerCommandResult{Status: app.OwnerCommandDone, Text: control.Text(text)}
}

// runOwnerCommand is what the host calls for an attached window. The host has
// already checked that the owner sent it.
func (w *Workspace) runOwnerCommand(ctx context.Context, request string, op control.OwnerCommand) (control.OwnerCommandResult, error) {
	var c hostCommand
	if err := json.Unmarshal(op.Input, &c); err != nil {
		return refusedCommand("This window and the Marshal host are of different versions. Nothing was run. Open the window again."), nil
	}
	if op.Command == hostCancelName {
		w.hostCommands.withdraw(c.Cancels)
		return doneCommand(""), nil
	}
	if c.Pressed.Before(w.hostCommands.started) {
		return control.OwnerCommandResult{Status: app.OwnerCommandLost}, nil
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, hostClientKey{}, op.Client), commandTimeout)
	defer cancel()
	defer context.AfterFunc(w.workers.context(), cancel)()
	w.hostCommands.begin(request, cancel)
	defer w.hostCommands.end(request)
	if c.Source != commandSourceChat {
		c.Source = commandSourceBoard
	}
	ctx = withoutBrowser(context.WithValue(ctx, commandSourceKey{}, c.Source))
	if op.Command == hostCardName {
		if c.Card == nil {
			return refusedCommand("Nothing was run."), nil
		}
		text, err := w.pressForClient(ctx, *c.Card)
		if err != nil {
			return refusedCommand(plainCommandError("That", err)), nil
		}
		return doneCommand(text), nil
	}
	// A card above is the host's own, whichever session the window shows.
	if c.Session != w.sessionID {
		return refusedCommand("This window shows another session than the Marshal host. Nothing was run."), nil
	}
	if op.Command == hostRestartModel {
		if c.Restart == nil || c.Restart.Target == "" || c.Restart.Provider != w.currentMarshalProvider() {
			return refusedCommand("The chat changed. The saved choice applies at the next start."), nil
		}
		return doneCommand(w.restartForModel(ctx, c.Restart.Provider, c.Restart.Target)), nil
	}
	name, place, known := commandPlaceOf(c.Line)
	if !known || place != runsInHost || name != string(op.Command) {
		return refusedCommand("This command does not run in the Marshal host. Nothing was run."), nil
	}
	text, err := w.cmd.Handle(c.Bound.apply(ctx), c.Line)
	_ = w.RefreshState(context.WithoutCancel(ctx))
	w.publishHostBoardSoon()
	if err != nil {
		w.logTUIError(c.Line, err)
		reason := plainCommandError(c.Line, err)
		if strings.TrimSpace(text) != "" {
			reason = text + "\n" + reason
		}
		return refusedCommand(reason), nil
	}
	return doneCommand(text), nil
}

// hostCardPress is an answer to a card of the Board. Key and Revision name the
// card that the owner had in view.
type hostCardPress struct {
	Kind          string
	Key, Revision string `json:",omitempty"`
	Choice        string `json:",omitempty"`
	Allow         bool   `json:",omitempty"`

	Inbox    *inbox.Decision         `json:",omitempty"`
	Expected *permission.Request     `json:",omitempty"`
	Ask      *app.OwnerAnswerBinding `json:",omitempty"`
}

const (
	pressFromYou      = "from-you"
	pressInbox        = "inbox"
	pressAsk          = "ask"
	pressRequirements = "requirements"
	pressOwnerCard    = "owner-card"
	pressPause        = "pause"
	pressOldWorkers   = "old-workers"
	pressStateCard    = "state-card"
	pressWorkerLimit  = "worker-limit"
	pressAdapter      = "adapter" // of the settings; Key is the provider
	pressWebOpened    = "web-opened"
)

var errCardGone = plainSentence("The card changed since this window showed it. Nothing was done; look at it again.", nil)

// pressForClient runs one press on the Board's own loop, like a press on the Web
// Board, and with the same handlers.
func (w *Workspace) pressForClient(ctx context.Context, p hostCardPress) (text string, err error) {
	defer w.publishHostBoardSoon()
	if p.Kind == hostLookAgain {
		w.findEngines()
		recheckSignIns(w.runtime)
		return "", nil
	}
	if p.Kind == pressPause && (p.Choice == "pause/continue" || strings.HasPrefix(p.Choice, "pause/check-")) {
		return w.continuePauseForClient(ctx, p)
	}
	done := make(chan struct{})
	if !w.postUI(ctx, func() {
		defer close(done)
		if ctx.Err() == nil {
			text, err = w.pressNow(ctx, p)
		} else {
			err = ctx.Err()
		}
	}) {
		return "", ctx.Err()
	}
	select {
	case <-done:
		return text, err
	case <-w.workers.context().Done():
		return "", errHostCommandUnknown
	}
}

func (w *Workspace) pressNow(ctx context.Context, p hostCardPress) (string, error) {
	before := w.outputSeq.Load()
	answered := func() (string, error) {
		text, bad := w.webAnswer(before)
		if bad != nil {
			return "", plainSentence(bad.Text, nil)
		}
		return text, nil
	}
	switch p.Kind {
	case pressFromYou:
		d, ok := w.hostCard(p.Key)
		if !ok || w.decisionRevision(d) != p.Revision {
			return "", errCardGone
		}
		text, err := w.decideFromYou(ctx, d, p.Allow, "operator delivery card")
		if errors.Is(err, errPlanCardChanged) {
			return "", errCardGone
		}
		return text, err
	case pressInbox:
		if p.Inbox == nil {
			return "", errCardGone
		}
		return "", w.decideBoundInbox(ctx, *p.Inbox, p.Expected)
	case pressAsk:
		if p.Ask == nil {
			return "", errCardGone
		}
		answer := *p.Ask
		answer.Actor = "owner:tui"
		r := w.answerAskBound(ctx, answer)
		if r.Status == app.OwnerAnswerQueued {
			return askAnswerWaiting, nil
		}
		return "", r.Err
	case pressRequirements:
		card := w.currentReq()
		if card == nil || requirementsRevision(card) != p.Revision {
			return "", errCardGone
		}
		if !card.complete() {
			return "", plainSentence("Answer the blank lines first; the Marshal asks them one at a time.", nil)
		}
		if !w.confirmShownRequirements(card) {
			return "", errCardGone
		}
		return answered()
	case pressOwnerCard:
		return w.pressOwnerCardNow(p, answered)
	case pressOldWorkers:
		text, err := w.decideOldWorkers(p.Revision, p.Choice)
		if errors.Is(err, errOldWorkersChanged) {
			return "", errCardGone
		}
		return text, err
	case pressStateCard:
		choice, value := stateChoice(p.Choice)
		text, err := w.decideStateCard(p.Key, choice, value)
		if errors.Is(err, errStateCardGone) {
			return "", errCardGone
		}
		return text, err
	case pressWebOpened:
		if p.Key != "" && w.webPageOffer() == p.Key {
			w.closeWebOffer(p.Key)
		}
		return "", nil
	case pressAdapter:
		return w.actOnAdapter(ctx, p.Key, p.Choice)
	case pressWorkerLimit:
		text, err := w.decideWorkerLimit(p.Revision, p.Choice)
		if errors.Is(err, errWorkerLimitChanged) {
			return "", errCardGone
		}
		return text, err
	case pressPause:
		z, ok := w.v2PauseNow(time.Now())
		if !ok || pauseRevision(z) != p.Revision {
			return "", errCardGone
		}
		switch p.Choice {
		case "accept-na":
			return architectureNAAccepted, w.acceptArchitectureNA(ctx, z, "terminal")
		case "drop":
			return w.dropPausedTask(ctx, z)
		}
		if !w.runPauseAction(p.Choice, z) {
			return "", errCardGone
		}
		return answered()
	}
	return "", errCardGone
}

// hostCard is the card with key among all that wait for the owner, whether or
// not it is the first.
func (w *Workspace) hostCard(key string) (v2Decision, bool) {
	in := w.flowInputs()
	found, _ := w.v2Candidates(w.v2OwnerCards(), in.now, in.panel, in.v.board.Inbox, in.v.gates, "")
	i := slices.IndexFunc(found, func(d v2Decision) bool { return d.key == key })
	if i < 0 {
		return v2Decision{}, false
	}
	return found[i], true
}

func (w *Workspace) pressOwnerCardNow(p hostCardPress, answered func() (string, error)) (string, error) {
	i := slices.IndexFunc(w.sharedOwnerCards(), func(c hostedCard) bool { return c.Key == p.Key && c.revision() == p.Revision })
	if i < 0 {
		return "", errCardGone
	}
	switch p.Choice {
	case "guard:u":
		w.guardUndoNow()
	case "next:n":
		w.clearNext()
		return "", nil
	default:
		if !w.clickOwnerRef(p.Choice) {
			return "", plainSentence("The Board did not take that choice now. Nothing was done.", nil)
		}
	}
	return answered()
}

// pauseRevision is what the owner saw of a pause: which one, and what its main
// action was.
func pauseRevision(z v2Pause) string {
	return waitingIdentity(z.runID, z.enter.binding, z.card.Binding, z.dropTask, strings.Join(z.enter.commands, "\n"))
}

// continuePauseForClient is actOnPause with the answer going back to the window
// that asked.
func (w *Workspace) continuePauseForClient(ctx context.Context, p hostCardPress) (string, error) {
	z, ok := w.v2PauseNow(time.Now())
	if !ok || pauseRevision(z) != p.Revision {
		return "", errCardGone
	}
	if strings.HasPrefix(p.Choice, "pause/check-") {
		if err := w.choosePauseChecker(ctx, z, p.Choice); err != nil {
			return "", err
		}
	}
	if z.wait {
		w.armQuotaResume(context.Background(), z.until)
		return "No provider has limit left yet: the run resumes as soon as one has, the work stays saved.", nil
	}
	if z.needsReworkPlan() {
		return w.continueRework(ctx, z)
	}
	stop := z.enter
	if stop.action == marshal.PauseUsePlan && stop.amendment.PlanID == "" {
		w.tellPlannerAboutCheck(ctx, stop.runID)
		return "The Marshal was asked to correct the check.", nil
	}
	ctx = pauseContinueContext(ctx, z)
	commands := append([]string(nil), stop.commands...)
	if len(commands) == 0 {
		commands = []string{"continue"}
	}
	if stop.runID != "" {
		ctx = context.WithValue(ctx, pausedRunKey{}, stop.runID)
	}
	if stop.amendment.PlanID != "" {
		ctx = context.WithValue(ctx, amendedPlanKey{}, stop.amendment)
	}
	before := w.outputSeq.Load()
	if ctx.Value(finalCheckContinueKey{}) == nil && ctx.Value(safetyContinueKey{}) == nil && w.queueStopWhileBusy(stop, commands) {
		text, _ := w.webAnswer(before)
		return text, nil
	}
	var text string
	for _, command := range commands {
		var err error
		if text, err = w.cmd.Handle(ctx, command); err != nil {
			w.logTUIError(command, err)
			return "", plainSentence(plainCommandError(command, err), err)
		}
	}
	_ = w.RefreshState(context.WithoutCancel(ctx))
	return text, nil
}
