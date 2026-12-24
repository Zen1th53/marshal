package tui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The Web Board is the Board in a local browser, on 127.0.0.1 only, behind
// a private link (internal/webboard): it shows the Board and lets the owner
// press the buttons of the card on screen and write to the Marshal
// (webboard_act.go). The open Board process
// hosts it when no serve host is attached. With serve, the terminal retrieves
// links as a client and never starts or stops the host's server. It is the full interface: the
// terminal home shows only what is happening, the one thing needed from the
// owner and where the Web Board is (board_home.go). It starts with the Board
// (autoStartWebBoard), and opens in the browser where there is a display;
// w, the palette and /marshal web reach it again. It stops when the Board
// closes when hosted locally; a serve-owned Board follows serve's lifetime.

// webBoards holds each workspace's running Web Board.
var webBoards sync.Map // *Workspace -> *webBoardState

type webBoardState struct {
	startMu sync.Mutex // server setup must not hold the paint-facing lock

	mu               sync.Mutex
	server           *webboard.Server
	closed           bool
	remote           func(context.Context) (string, error)
	remoteRunning    bool
	remoteLinkReused bool
	copyLink         string
	copyAnswer       string
	copySeq          uint64
	pendingLinks     map[string]string
	remoteHost       string
	remoteEpoch      uint64
	// retry is the task r would retry, noted on the input loop at each
	// paint (noteWebRetry), "" for none.
	retry string
	// opened is set once the browser was opened on it.
	opened        bool
	inboxDecision string
}

// UseHostBoard selects the lifecycle owner's Board before the terminal starts.
// The optional status exchange follows that Board's refusals without using a link.
func (w *Workspace) UseHostBoard(link func(context.Context) (string, error), failure ...hostFailureExchange) {
	s := w.webBoard()
	s.mu.Lock()
	if link == nil || len(failure) > 1 || s.server != nil || s.remote != nil || s.closed {
		s.mu.Unlock()
		panic("host Board must be selected once before startup")
	}
	s.remote = link
	s.mu.Unlock()
	if len(failure) == 1 && failure[0] != nil {
		w.watchHostBoardFailure(failure[0])
	}
}

// WatchHostBoardLink follows the host's replay notice off the paint loop.
func (w *Workspace) WatchHostBoardLink(status func(context.Context) (bool, error)) {
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				w.refreshHostBoardLinkStatus(ctx, status)
			}
		}
	})
}

func (w *Workspace) refreshHostBoardLinkStatus(ctx context.Context, status func(context.Context) (bool, error)) {
	s := w.webBoard()
	s.mu.Lock()
	running, epoch := s.remoteRunning && !s.closed, s.remoteEpoch
	s.mu.Unlock()
	if !running {
		return
	}
	check, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	reused, err := status(check)
	if err != nil {
		return
	}
	s.mu.Lock()
	changed := !s.closed && s.remoteEpoch == epoch && s.remoteLinkReused != reused
	if changed {
		s.remoteLinkReused = reused
	}
	s.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

func (w *Workspace) webBoardLink() (string, error) {
	s := w.webBoard()
	s.mu.Lock()
	remote, closed, epoch := s.remote, s.closed, s.remoteEpoch
	s.mu.Unlock()
	if closed {
		return "", errWorkspaceClosing
	}
	if remote != nil {
		ctx, cancel := context.WithTimeout(w.workers.context(), 5*time.Second)
		defer cancel()
		link, err := remote(ctx)
		var host string
		if err == nil {
			if u, parseErr := url.Parse(link); parseErr == nil && u.Scheme == "http" {
				host = u.Host
			}
		}
		s.mu.Lock()
		if !s.closed && s.remoteEpoch == epoch {
			s.remoteRunning = err == nil
			s.remoteHost = host
			if err != nil {
				s.remoteLinkReused = false
				s.remoteEpoch++
			}
		} else if err == nil {
			err = errors.New("the host Board connection changed; request a new link")
		}
		s.mu.Unlock()
		return link, err
	}
	server, err := w.webBoardServer()
	if err != nil {
		return "", err
	}
	return server.Link()
}

// hostBoardDisconnected also invalidates any link request still in flight.
func (w *Workspace) hostBoardDisconnected() {
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.remote != nil {
		s.remoteRunning = false
		s.remoteLinkReused = false
		s.remoteHost = ""
		s.remoteEpoch++
	}
}

// webBoardOrigins reports the known Board origins without starting a server.
// The review page reads them on each request.
func (w *Workspace) webBoardOrigins() []string {
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if s.remote != nil {
		if s.remoteHost == "" {
			return nil
		}
		return []string{"http://" + s.remoteHost}
	}
	if server := s.runningLocalServer(); server != nil {
		if _, port, err := net.SplitHostPort(server.Addr()); err == nil {
			return []string{"http://127.0.0.1:" + port, "http://localhost:" + port}
		}
	}
	return nil
}

func (w *Workspace) webBoardIsRemote() bool {
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remote != nil
}

// runningLocalServer reads the local server with s.mu held.
func (s *webBoardState) runningLocalServer() *webboard.Server {
	if s.closed || s.remote != nil || s.server == nil {
		return nil
	}
	select {
	case <-s.server.Done():
		return nil
	default:
		return s.server
	}
}

// webBoardStart and webBoardOpen are the server and the browser opener;
// tests replace them. The opener is the architecture view's.
var (
	webBoardStart = webboard.Start
	webBoardOpen  = openArchitectureBrowser
)

// webOpenAtStart reports whether the Board opens the browser on the Web
// Board when it starts. It does not, unless the owner asked for it: the
// web-auto-open preference set to on, or MARSHAL_WEB_OPEN=1. A launch never
// opens a tab in the owner's browser uninvited; the Web Board still starts
// and w opens it.
func webOpenAtStart() bool {
	switch strings.TrimSpace(v2Getenv("MARSHAL_WEB_OPEN")) {
	case "0":
		return false
	case "1":
		return true
	}
	return settingscatalog.UserPreference("web-auto-open") == "on"
}

// autoStartWebBoard starts the Web Board as the Board opens and, where
// there is a display, opens it in the browser. With no display the home
// screen's Web line says so and /marshal web (or w) offers to copy the link. It runs
// off the input loop (Run starts it in the background); the link is
// written nowhere but the app window's private launcher page (package browser).
func (w *Workspace) autoStartWebBoard(ctx context.Context) {
	url, err := w.webBoardLink()
	if err != nil {
		return
	}
	w.requestRepaint()
	if headlessDisplay() || !webOpenAtStart() {
		return
	}
	seq := w.outputSeq.Load()
	if reply, err := w.presentWebBoardLink(ctx, url); isWebLinkReply(reply) {
		w.postUI(ctx, func() {
			w.finishBrowserAnswer(seq, "/marshal web", reply, err)
		})
	}
}

// noteWebOpened records that the browser was opened on the Web Board.
func (w *Workspace) noteWebOpened() {
	s := w.webBoard()
	s.mu.Lock()
	s.opened = true
	s.mu.Unlock()
	w.requestRepaint()
}

// webState is the Web Board's state for the view model's Web line. It
// never starts the server and holds no link.
func (w *Workspace) webState() vm.Web {
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	running := s.remoteRunning && !s.closed
	reused := running && s.remoteLinkReused
	if server := s.runningLocalServer(); server != nil {
		running, reused = true, server.LinkReused()
	}
	return vm.Web{Running: running, Opened: running && s.opened, NoDisplay: headlessDisplay(), LinkReused: reused}
}

// webBoardSink is the owner actions' sink for w, set in init: the action
// path reaches the commands the Board runs, which reach /marshal web, so a
// direct reference would be an initialization cycle.
var webBoardSink func(w *Workspace) webboard.Sink

func init() {
	webBoardSink = func(w *Workspace) webboard.Sink { return w.webBoardAct }
}

var errWorkspaceClosing = errors.New("workspace is closing")

func (w *Workspace) webBoard() *webBoardState {
	s, _ := webBoards.LoadOrStore(w, &webBoardState{})
	return s.(*webBoardState)
}

// The drawer reads Note while the terminal shows the waiting label.
func webHandInNotes(tasks []vm.Task) {
	for i, row := range tasks {
		if row.Waiting != nil && (strings.Contains(row.Waiting.Label, " was not allowed to ") || strings.Contains(row.Waiting.Label, "could not run this compound command")) {
			tasks[i].Note = row.Waiting.Label
		}
	}
}

// webBoardFrame is one frame for the browser: the frame the terminal Board
// paints (paintV2), with its screen chosen the same way. It calls no paint
// function, so it moves no selection, hit region or shown card. It runs on
// the server's goroutines, never with w.mu held.
func (w *Workspace) webBoardFrame() vm.Board {
	b := w.boardV2()
	webHandInNotes(b.Tasks)
	b.Inbox.Open = make([]string, len(b.Inbox.Refs))
	for i, ref := range b.Inbox.Refs {
		// A notice such as readiness has no request to open.
		if key := w.inboxDecisionKey(ref); key != "" {
			b.Inbox.Open[i] = webInboxID(ref)
			// A revision can add its version to the key of the row.
			if d := b.Decision; d != nil && (d.Revision == key || strings.HasPrefix(d.Revision, key+":")) {
				b.Inbox.Selected = b.Inbox.Open[i]
			}
		}
	}
	b.Inbox.BesideOpen = make([]string, len(b.Inbox.BesideRefs))
	for i, key := range b.Inbox.BesideRefs {
		b.Inbox.BesideOpen[i] = webInboxID(webBesideRef(key))
	}
	if key := w.webInboxDecision(); key != "" {
		in := w.flowInputs()
		if d, ok := w.v2DecisionFrom(in.now, in.panel, in.v.board.Inbox, in.v.gates, key, in.architectureBlocks()); ok {
			b.Decision = w.boardDecisionCard(d, in.v.gates)
			b.Paused = nil
			b.Inbox.Inspecting, b.Inbox.Selected = true, ""
		}
	}
	w.launch.mu.Lock()
	b.ProjectNotice = w.launch.notice
	w.launch.mu.Unlock()
	w.webGauges(&b)
	w.webEngineRows(&b)
	failure := w.boardCommandFailure()
	b.CommandFailure, b.CommandFailureSequence = webWords(failure.text), failure.sequence
	for _, text := range []*string{&b.Chat.Error, &b.NowLine.FromYou, &b.NowLine.Marshal, &b.NowLine.Work, &b.Marshal.Doing} {
		*text = webWords(*text)
	}
	webEvents(&b)
	webChecks(&b)
	if snap := w.archSnapshotNow(); snap.Loaded && snap.Status.Exists {
		// The revision the header, the inbox and the review page name.
		rev := snap.Status.ProposedRevision()
		if !snap.Status.Accepted {
			rev = w.proposedArchRevision(snap.Status)
		}
		b.Architecture = &vm.ArchitectureStatus{
			Revision: rev, Accepted: snap.Status.Accepted, OwnerAccepted: snap.Status.OwnerAccepted, Requests: snap.Status.Requests,
			Withdrawn: snap.Status.WithdrawnNote,
		}
	}
	state := w.GetUIState()
	empty := w.currentFlowPanel(state) == nil
	_, goalGiven := w.activeGoalNow(empty, state.Goal)
	goalGiven = goalGiven || empty && w.nextGoalStarted()
	b.Screen = v2Screen(b, empty, w.planningNow(empty, state.Goal) || goalGiven || empty && w.manualStage.Load() != nil)
	if b.Now.IsZero() {
		b.Now = boardNow()
	}
	// The key bar is the terminal's. With no card the page gets the
	// screen's own buttons it may press instead (webScreenKeys); a card
	// brings its own.
	b.Keys = nil
	if b.Decision == nil && b.Paused == nil {
		if !b.LastRun {
			b.Keys = w.webScreenKeys()
		}
	}
	return b
}

// webBesideRef names a waiting card that has no row in the Inbox, by the key of
// its decision.
func webBesideRef(key string) string {
	if key == "" {
		return ""
	}
	return "beside:" + key
}

func webInboxID(ref string) string {
	if ref == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(ref))
	return fmt.Sprintf("%x", sum[:12])
}

func (w *Workspace) webInboxDecision() string {
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inboxDecision
}

func (w *Workspace) setWebInboxDecision(key string) {
	s := w.webBoard()
	s.mu.Lock()
	s.inboxDecision = key
	s.mu.Unlock()
}

func (w *Workspace) v2WebDecisionNow(now time.Time, inspecting bool) (v2Decision, bool) {
	if !inspecting {
		return w.v2HomeDecisionNow(now)
	}
	in := w.flowInputs()
	if key := w.webInboxDecision(); key != "" {
		return w.v2DecisionFrom(now, in.panel, in.v.board.Inbox, in.v.gates, key, in.architectureBlocks())
	}
	return v2Decision{}, false
}

// webBoardServer is the workspace's Web Board, started when it is not
// running.
func (w *Workspace) webBoardServer() (*webboard.Server, error) {
	s := w.webBoard()
	s.startMu.Lock()
	defer s.startMu.Unlock()
	s.mu.Lock()
	closed, remote, server := s.closed, s.remote, s.server
	s.mu.Unlock()
	if closed {
		return nil, errWorkspaceClosing
	}
	if remote != nil {
		return nil, errors.New("Board is hosted by serve")
	}
	if server != nil {
		select {
		case <-server.Done():
		default:
			return server, nil
		}
	}
	setup.Publish(setup.Check())
	srv, err := webBoardStart(w.webBoardFrame, webBoardSink(w))
	if err != nil {
		return nil, err
	}
	// settingsRev moves when the display read sees the store or the Board
	// change; the Web Board rereads capabilities only then (or after its
	// max age), not on every frame.
	settingsRev := new(atomic.Uint64)
	srv.ConfigureDisplay(w.webDisplaySource(settingsRev))
	srv.ConfigureActionFailure(w.OperatorBoardFailure)
	srv.ConfigureDetails(w.webDetailsSource())
	srv.ConfigureDiffSources(w.webDiffSources())
	srv.ConfigureWorkerOutput(w.webWorkerOutput())
	srv.ConfigureThread(w.webThreadSource)
	srv.ConfigureConversation(w.webSessions())
	srv.ConfigureProvider(w.webProviderControl())
	// The Team page asks for an explicit limits read when it opens and on
	// Refresh limits; the polling service runs it off this request.
	srv.ConfigureLimitsRefresh(w.polling.RefreshLimits)
	srv.ConfigureProjectNotice(w.webNoticeShown)
	srv.ConfigureArchitecture(func(ctx context.Context) (architectureworkspace.Snapshot, error) {
		var observations []architectureworkspace.Finding
		service, runID, run := w.webDetailRun(ctx)
		if service != nil {
			for _, task := range run.Tasks {
				if _, attempt, ok := latestAttempt(ctx, service, runID, task); ok {
					if review, err := service.Store.GetMarshalReview(ctx, runID, task.PlanTaskID, attempt); err == nil {
						observations = append(observations, architectureworkspace.Reviewer(w.webSecrets(review.Value.ArchitectureMismatches))...)
						if review.Value.Independent != nil {
							observations = append(observations, architectureworkspace.Reviewer(w.webSecrets(review.Value.Independent.ArchitectureMismatches))...)
						}
					}
				}
			}
		}
		snapshot, err := w.runtime.ArchitectureWorkspace(ctx, observations...)
		snapshot.RedactDetails(w.webSecret)
		return snapshot, err
	}, func(ctx context.Context, kind string, revision int64) (architectureworkspace.Snapshot, error) {
		snapshot, err := w.runtime.ArchitectureSetHistory(ctx, kind, revision)
		snapshot.RedactDetails(w.webSecret)
		return snapshot, err
	})
	srv.ConfigureArchitectureReview(w.webArchitectureReview, func() {
		w.revokeBoardArchitectureReviews()
		w.requestRepaint()
	})
	w.mu.RLock()
	rt, st := w.runtime, w.store
	w.mu.RUnlock()
	if rt != nil {
		srv.ConfigureMemory(w.webMemorySource())
	}
	srv.ConfigureReport(w.webReportSource())
	srv.ConfigureProblemReports(&webboard.ProblemConfig{Root: w.workDir, Dir: reportStateDir})
	if st != nil {
		if err := srv.ConfigureSettings(webboard.SettingsConfig{
			SourceContext: w.webSettingsStateContext, Revision: settingsRev.Load, Store: st,
			CurrentStore: func() *store.Store { w.mu.RLock(); defer w.mu.RUnlock(); return w.store },
			Reconcile:    w.reconcileWebRequests, AuditContinue: w.auditWebContinue,
		}); err != nil {
			srv.Close()
			return nil, err
		}
	}
	s.mu.Lock()
	closed, remote = s.closed, s.remote
	if !closed && remote == nil {
		s.server = srv
	}
	s.mu.Unlock()
	if closed || remote != nil {
		srv.Close()
		if closed {
			return nil, errWorkspaceClosing
		}
		return nil, errors.New("Board is hosted by serve")
	}
	return srv, nil
}

// closeWebBoard stops the Web Board and refuses a new one; Close calls it.
func (w *Workspace) closeWebBoard() {
	// Marked closed even when it never started, so a late key or command
	// during shutdown cannot start one that nothing stops.
	s := w.webBoard()
	s.mu.Lock()
	s.closed = true
	srv := s.server
	s.server = nil
	s.remoteRunning = false
	s.copyLink, s.copyAnswer, s.pendingLinks = "", "", nil
	s.remoteHost = ""
	s.mu.Unlock()
	srv.Close()
}

// OperatorBoardLink issues a link from the lifecycle owner's local Board.
func (w *Workspace) OperatorBoardLink() (string, error) {
	return w.webBoardLink()
}

// OperatorBoardLinkReused reports the local Board's replay notice.
func (w *Workspace) OperatorBoardLinkReused() bool {
	return w.webState().LinkReused
}

// marshalWeb opens a fresh link or offers it for copying.
func (w *Workspace) marshalWeb() (string, error) {
	return w.openWebBoard(w.workers.context())
}

func (w *Workspace) openWebBoard(ctx context.Context) (string, error) {
	link, err := w.webBoardLink()
	if err != nil {
		return "", err
	}
	w.webPageOpened()
	return w.presentWebBoardLink(ctx, link)
}

func (w *Workspace) presentWebBoardLink(ctx context.Context, link string) (string, error) {
	if browserKeptClosed() {
		return w.webLinkReply(link, "Automatic browser opening is disabled."), nil
	}
	if headlessDisplay() {
		return w.webLinkReply(link, "There is no display here."), nil
	}
	if err := webBoardOpen(ctx, link); err != nil {
		if errors.Is(err, errBrowserKeptClosed) {
			return w.webLinkReply(link, "Automatic browser opening is disabled."), nil
		}
		const reason = "Your browser could not be opened."
		return w.webLinkReply(link, reason), plainSentence(reason, err)
	}
	w.noteWebOpened()
	return webOpeningText, nil
}

// openWebBoardKey is the Board's w. The browser launch runs outside the input loop.
func (w *Workspace) openWebBoardKey() {
	if headlessDisplay() {
		resp, err := w.marshalWeb()
		w.recordCommandResult("/marshal web", resp, err)
		return
	}
	if !browserKeptClosed() {
		w.setOutput(webOpeningText, false)
	}
	seq := w.outputSeq.Load()
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		resp, err := w.openWebBoard(ctx)
		w.postUI(ctx, func() {
			w.finishBrowserAnswer(seq, "/marshal web", resp, err)
		})
	})
}

const webOpeningText = "Web Board: opening in your browser. For another screen, /marshal web copy puts a fresh link on the clipboard."

const webLinkHeading = "Web Board link"

// Command answers can be relayed. Keep destinations private until the UI
// accepts a reply, including when two outstanding replies have identical text.
func (w *Workspace) webLinkReply(link, reason string) string {
	reply := fmt.Sprintf("%s\n%s?t=…\n%s\nPress c to copy the private link or use /marshal web copy for a fresh one. It works once and expires after %d minutes.", webLinkHeading, architectureShownURL(link), reason, webboard.LinkLifetime/time.Minute)
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return reply
	}
	if s.pendingLinks == nil {
		s.pendingLinks = make(map[string]string)
	}
	base := reply
	for i := 2; s.pendingLinks[reply] != ""; i++ {
		reply = fmt.Sprintf("%s (link %d)", base, i)
	}
	s.pendingLinks[reply] = link
	return reply
}

func (w *Workspace) finishBrowserAnswer(seq uint64, cmd, reply string, err error) {
	w.recordCommandResultAt(commandSourceBoard, cmd, reply, err, &seq)
	w.requestRepaint()
}

// bindAnswerLink runs under w.mu as the answer and its sequence are published.
func (w *Workspace) bindAnswerLink(answer string) {
	if !isWebLinkReply(answer) {
		return
	}
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	base, _, clipboard := strings.Cut(answer, "\nClipboard")
	if !clipboard || base != s.copyAnswer || s.copySeq+1 != w.outputSeq.Load() {
		s.copyLink = s.pendingLinks[answer]
		delete(s.pendingLinks, answer)
	}
	s.copyAnswer, s.copySeq = base, w.outputSeq.Load()
}

func (w *Workspace) answerDestination(answer string, seq uint64) string {
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	base, _, _ := strings.Cut(answer, "\nClipboard")
	if base == s.copyAnswer && s.copySeq == seq && seq == w.outputSeq.Load() {
		return s.copyLink
	}
	return ""
}

func (w *Workspace) ownerLinkAnswer(answer string) string {
	if !isWebLinkReply(answer) {
		return answer
	}
	// A direct command caller may preview the masked reply before publication.
	s := w.webBoard()
	s.mu.Lock()
	link := s.pendingLinks[answer]
	s.mu.Unlock()
	if link == "" {
		link = w.answerDestination(answer, w.outputSeq.Load())
	}
	return restoreBoardLink(answer, link)
}

func restoreBoardLink(answer, link string) string {
	if link == "" {
		return answer
	}
	return strings.Replace(answer, architectureShownURL(link)+"?t=…", link, 1)
}

func isWebLinkReply(answer string) bool {
	return strings.HasPrefix(answer, webLinkHeading+"\n")
}

// The server serializes display reads. The cached Board is immutable.
// Refresh the inexpensive system and clock fields on a copy, leaving the
// task history and cards alone until their inputs change. settingsRev, when
// set, moves whenever a store write, a repaint or a new frame revision is
// seen, so the settings capabilities are reread only then.
func (w *Workspace) webDisplaySource(settingsRev *atomic.Uint64) func(uint64) vm.Board {
	var changes boardChanges
	var last vm.Board
	var revision, epoch uint64
	var collected time.Time
	return func(frameRev uint64) vm.Board {
		now := boardNow()
		w.refreshWebEngines(now)
		rev := w.boardRevision.Load()
		w.mu.RLock()
		st := w.store
		w.mu.RUnlock()
		changed := changes.changed(w.workers.context(), st)
		if settingsRev != nil && (changed || rev != revision || epoch != frameRev) {
			settingsRev.Add(1)
		}
		if changed || rev != revision || epoch != frameRev || now.Sub(collected) >= 30*time.Second || w.workRunning() || w.boardNeedsProgress() {
			last = w.webBoardFrame()
			collected, revision, epoch = now, rev, frameRev
			return last
		}
		b := last
		if b.Steps.Quiet > 0 && now.After(b.Now) {
			b.Steps.Quiet += now.Sub(b.Now)
		}
		b.Now, b.Top.Clock = now, now
		w.collectV2System(&b)
		w.webGauges(&b)
		b.Web = w.webState()
		return b
	}
}
