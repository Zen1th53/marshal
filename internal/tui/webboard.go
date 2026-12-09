package tui

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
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
	remoteHost       string
	remoteEpoch      uint64
	// retry is the task r would retry, noted on the input loop at each
	// paint (noteWebRetry), "" for none.
	retry string
	// opened is set once the browser was opened on it.
	opened bool
}

// UseHostBoard selects link retrieval from serve before the terminal starts.
// Closing this workspace detaches the client and leaves the host Board running.
func (w *Workspace) UseHostBoard(link func(context.Context) (string, error)) {
	s := w.webBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	if link == nil || s.server != nil || s.remote != nil || s.closed {
		panic("host Board must be selected once before startup")
	}
	s.remote = link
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
// screen's Web line says so and /marshal web (or w) shows the link. It runs
// off the input loop (Run starts it in the background); the link is never
// written anywhere.
func (w *Workspace) autoStartWebBoard(ctx context.Context) {
	url, err := w.webBoardLink()
	if err != nil {
		return
	}
	w.requestRepaint()
	if headlessDisplay() || !webOpenAtStart() {
		return
	}
	// A fresh one-use link: the page spends it as it opens, so the copy in
	// the opener's argv or the browser's history is worthless after.
	if err := webBoardOpen(ctx, url); err != nil {
		return
	}
	w.noteWebOpened()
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

// webBoardFrame is one frame for the browser: the frame the terminal Board
// paints (paintV2), with its screen chosen the same way. It calls no paint
// function, so it moves no selection, hit region or shown card. It runs on
// the server's goroutines, never with w.mu held.
func (w *Workspace) webBoardFrame() vm.Board {
	b := w.boardV2()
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
	srv, err := webBoardStart(w.webBoardFrame, webBoardSink(w))
	if err != nil {
		return nil, err
	}
	srv.ConfigureDetails(w.webDetailsSource())
	// The Team page asks for an explicit limits read when it opens and on
	// Refresh limits; the polling service runs it off this request.
	srv.ConfigureLimitsRefresh(w.polling.RefreshLimits)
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
	if st != nil {
		if err := srv.ConfigureSettings(webboard.SettingsConfig{SourceContext: w.webSettingsStateContext, Store: st, CurrentStore: func() *store.Store { w.mu.RLock(); defer w.mu.RUnlock(); return w.store }, Reconcile: w.reconcileWebRequests}); err != nil {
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
	s.remoteHost = ""
	s.mu.Unlock()
	srv.Close()
}

// marshalWeb is /marshal web: it starts the Web Board if needed, opens it in
// the browser where there is a display, and answers. The link can act for
// the owner, so it is shown only where it has to be: in the footer when no
// browser can be opened, never in Activity (which the Web Board itself
// shows), a file, the home screen or the Marshal. Each link works once (the
// page spends it for its own secret), so a copy left in the footer, the
// browser opener's argv or the browser's history is worthless once the
// owner's page opened; each /marshal web brings a fresh one.
func (w *Workspace) marshalWeb() (string, error) {
	url, err := w.webBoardLink()
	if err != nil {
		return "", err
	}
	// The link comes first, so a narrow footer still shows it whole.
	const what = webLinkWarning
	if headlessDisplay() {
		return url + what + " · no display here: open the link in a browser on this computer", nil
	}
	failed, err := w.openWebBrowser(url, url+what)
	if err != nil {
		return "", err
	}
	// The browser's answer comes off the input loop, and the caller writes
	// this response over whatever is shown once it returns: a launcher that
	// fails at once is reported here, so "opening" is never written after
	// the failure it would hide.
	select {
	case openErr := <-failed:
		if openErr != nil {
			return "", errors.New("your browser could not be opened. Open this link in a browser on this computer: " + url + what)
		}
	case <-time.After(webOpenGrace):
	}
	address, _, _ := strings.Cut(url, "?")
	return "Web Board: opening in your browser (" + address + ", this computer only). Each /marshal web opens a new link.", nil
}

// openWebBrowser opens the one-use link url in the browser off the input
// loop. When the browser cannot be opened, fallback (the link with its
// warning, or "" to keep the link off screen) goes to the footer.
//
// The returned channel receives the opener's result once (nil on success).
func (w *Workspace) openWebBrowser(url, fallback string) (<-chan error, error) {
	result := make(chan error, 1)
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		err := webBoardOpen(ctx, url)
		result <- err
		if err != nil {
			if fallback != "" {
				w.setOutput("Your browser could not be opened. Open this link in a browser on this computer: "+fallback, true)
			} else {
				w.setOutput("Your browser could not be opened: /marshal web shows the Web Board's link to open.", true)
			}
			return
		}
		w.noteWebOpened()
	}) {
		return nil, errWorkspaceClosing
	}
	return result, nil
}

// webOpenGrace is how long /marshal web waits for a launcher that fails at
// once before it answers "opening".
var webOpenGrace = 300 * time.Millisecond

// openWebBoardKey is the Board's w: it opens the Web Board in the browser
// on a fresh one-use link, and mints no other. The private link is shown
// only where no browser could take it: with no display (/marshal web's
// answer), or when the opener failed, which left that same link unspent.
// For another screen, /marshal web copy puts a fresh link on the clipboard.
func (w *Workspace) openWebBoardKey() {
	if headlessDisplay() {
		resp, err := w.marshalWeb()
		w.recordCommandResult("/marshal web", resp, err)
		return
	}
	url, err := w.webBoardLink()
	if err != nil {
		w.recordCommandResult("/marshal web", "", err)
		return
	}
	// Said before the opener runs: a failure it reports replaces this, and
	// this never lands after the failure.
	w.setOutput(webOpeningText, false)
	if _, err := w.openWebBrowser(url, url+webLinkWarning); err != nil {
		w.recordCommandResult("/marshal web", "", err)
	}
}

// webOpeningText is the footer while w opens the Web Board.
const webOpeningText = "Web Board: opening in your browser. For another screen, /marshal web copy puts a fresh link on the clipboard."

// webLinkWarning follows a printed Web Board link.
const webLinkWarning = " · Web Board: this computer only; the link works once and can act for you, keep it private"
