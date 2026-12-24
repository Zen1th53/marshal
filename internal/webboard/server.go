package webboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/browser"
)

// Source builds one Board frame. The server calls it on its own goroutines,
// never on the terminal's input loop, and the caller must not hold any lock
// the Board's collectors take.
type Source func() vm.Board

//go:embed page/*.html page/*.css page/*.js
var pageFS embed.FS

// Content-Security-Policy of every response: nothing but this origin, no
// inline script or style, no frames, no forms.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; frame-src http://127.0.0.1:*; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

var (
	// frameEvery is the shortest time between two frames (at most 4/s during activity).
	frameEvery = 250 * time.Millisecond
	// heartbeatEvery keeps an idle event stream open through proxies and
	// lets the page notice a dead one.
	heartbeatEvery = 15 * time.Second
)

// maxStreams bounds the open event streams.
const maxStreams = 16

const (
	frameWait         = 400 * time.Millisecond
	frameWriteTimeout = 500 * time.Millisecond
)

// Server is one running Web Board.
type Server struct {
	addr string // 127.0.0.1:PORT
	port string
	// token is the page's bearer secret for the API. It is never in a link,
	// on a screen or in a file: a page gets it only by spending a link
	// (POST /api/session). tokenMu also guards the link and replay state.
	tokenMu      sync.Mutex
	token        string
	revokedToken string
	links        map[string]time.Time
	spent        map[string]bool // true if the link issued the current bearer
	// demo keeps one fixed link that is never spent (the demo only).
	demo          bool
	source        Source
	sink          Sink
	actionFailure atomic.Pointer[func(*app.CommandFailureUpdate) app.CommandFailureState]
	// actKey signs the action tokens; epoch counts the actions taken, so a
	// token works once.
	actKey             []byte
	actMu              sync.Mutex
	settingsGeneration uint64
	settings           settingsPointer
	commandSpent       map[string]int64
	// settingsTokens caches minted settings action tokens by binding.
	settingsTokMu  sync.Mutex
	settingsTokens map[string]cachedSettingsToken
	previews       map[string]Confirmation
	details        detailsPointer
	diffSources    diffSourcesPointer
	workerOutput   workerOutputPointer
	architecture   architecturePointer
	review         atomic.Pointer[architectureReviewAccess]
	memory         memoryPointer
	thread         threadFeed
	conversation   atomic.Pointer[ConversationControl]
	provider       atomic.Pointer[ProviderControl]
	limitsRefresh  limitsRefreshPointer
	projectNotice  atomic.Pointer[func(context.Context, string) error]
	// report builds the Settings view's problem report; reportBusy lets
	// one build run at a time.
	report     reportPointer
	reportBusy sync.Mutex
	// problem is the Report a problem form (problem.go): its previews are
	// kept here until one Submit sends one.
	problem         problemPointer
	problemMu       sync.Mutex
	problemDrafts   map[string]problemDraft
	problemSendBusy sync.Mutex

	listener net.Listener
	http     *http.Server
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}

	sourceMu   sync.Mutex
	display    func(revision uint64) vm.Board
	frameMu    sync.Mutex
	closed     bool
	lastBuilt  time.Time
	lastKey    []byte
	lastBody   []byte
	seq        uint64
	epoch      uint64
	renewed    uint64 // how often a frame had to be built again at once
	frameRev   uint64
	frameBuild *frameBuild
	// The host gauges of the last frame built and the last vitals event
	// (vitals.go); frameMu guards them.
	vitals      Vitals
	vitalsKnown bool
	vitalsSent  Vitals
	vitalsBody  []byte
	vitalsSeq   uint64

	settingsReadMu sync.Mutex
	settingsRead   *frameSettingsRead

	// frameMu guards detached frame and settings work and its completion.
	detached     int
	detachedDone chan struct{}

	subMu   sync.Mutex
	subs    map[chan struct{}]struct{}
	running bool

	closeOnce sync.Once
}

// Start serves source on 127.0.0.1 at a random port with a fresh 256-bit
// token. A nil sink keeps the page read-only. The server runs until Close.
func Start(source Source, sink Sink) (*Server, error) {
	return start("127.0.0.1:0", "", source, sink)
}

// randomToken is n random bytes, URL-safe base64 without padding.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// start is Start on addr; a non-empty token is used as given (the demo).
func start(addr, token string, source Source, sink Sink) (*Server, error) {
	if source == nil {
		return nil, errors.New("web board: no source")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		return nil, fmt.Errorf("web board: %q is not a 127.0.0.1 address", addr)
	}
	demo := token != ""
	if !demo {
		if token, err = randomToken(32); err != nil {
			return nil, err
		}
	}
	actKey := make([]byte, 32)
	if _, err := rand.Read(actKey); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("web board: listen: %w", err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		addr: "127.0.0.1:" + port, port: port, token: token, source: source, sink: sink, actKey: actKey, listener: ln,
		ctx: ctx, cancel: cancel, done: make(chan struct{}), subs: map[chan struct{}]struct{}{},
		links: map[string]time.Time{}, spent: map[string]bool{}, demo: demo,
	}
	// No Read or WriteTimeout: the event stream is long-lived. Closing the base
	// context ends every stream.
	s.http = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		defer close(s.done)
		_ = s.http.Serve(ln)
	}()
	browser.SweepLaunchers()
	return s, nil
}

// Addr is the host:port the server listens on.
func (s *Server) Addr() string { return s.addr }

// Done is closed once the server stopped serving.
func (s *Server) Done() <-chan struct{} { return s.done }

// Close stops the server and ends every open stream.
func (s *Server) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.cancel()
		s.frameMu.Lock()
		s.closed = true
		joined := s.detachedDone
		s.frameMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.http.Shutdown(ctx); err != nil {
			_ = s.http.Close()
		}
		_ = s.listener.Close()
		<-s.done
		browser.ForgetBoard(s.linkBase())
		if joined != nil {
			timer := time.NewTimer(closeJoinWait)
			defer timer.Stop()
			select {
			case <-joined:
			case <-timer.C:
			}
		}
	})
}

// startDetached requires frameMu and a live server.
func (s *Server) startDetached() {
	if s.detached == 0 {
		s.detachedDone = make(chan struct{})
	}
	s.detached++
}

func (s *Server) finishDetached() {
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	s.detached--
	if s.detached == 0 {
		close(s.detachedDone)
		s.detachedDone = nil
	}
}

// closeJoinWait bounds how long Close waits for a frame build or settings
// read still running, so a source stuck on a lock cannot hold shutdown.
const closeJoinWait = time.Second

// LinkLifetime is the maximum time an unused one-time link can be spent.
const LinkLifetime = 5 * time.Minute

// maxLinks bounds outstanding links and remembered links from older sessions.
const maxLinks = 64

// makeLinkRoom drops expired links and, at capacity, the oldest unused link.
func (s *Server) makeLinkRoom(now time.Time) {
	var oldest string
	var first time.Time
	for secret, expires := range s.links {
		if !now.Before(expires) {
			delete(s.links, secret)
		} else if oldest == "" || expires.Before(first) {
			oldest, first = secret, expires
		}
	}
	if len(s.links) >= maxLinks {
		delete(s.links, oldest)
	}
}

// Link is a new link for the owner to open: the address with a fresh
// one-use secret, so each open of the Web Board (each browser tab) has its
// own. The demo's link is its fixed token.
func (s *Server) Link() (string, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	if s.demo {
		return s.linkURL(s.token), nil
	}
	link, err := randomToken(32)
	if err != nil {
		return "", err
	}
	now := time.Now()
	s.makeLinkRoom(now)
	s.links[link] = now.Add(LinkLifetime)
	browser.SweepLaunchersLater()
	return s.linkURL(link), nil
}

func (s *Server) linkBase() string { return "http://" + s.addr + "/" }

func (s *Server) linkURL(secret string) string { return s.linkBase() + "?t=" + secret }

// LinkUnspent lets a terminal card replace a displayed link after use.
func (s *Server) LinkUnspent(raw string) bool {
	secret, ok := strings.CutPrefix(raw, "http://"+s.addr+"/?t=")
	if !ok {
		return false
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	return s.linkUnspentLocked(secret)
}

// bearer is the request's "Authorization: Bearer <value>", "" for none.
func bearer(q *http.Request) string {
	v, _ := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer ")
	if !strings.HasPrefix(q.Header.Get("Authorization"), "Bearer ") {
		return ""
	}
	return v
}

func equalSecret(a, b string) bool {
	return a != "" && len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// authorized reports whether the request carries the page's API secret as
// "Authorization: Bearer <token>". A page gets it by spending its link
// (serveSession) and keeps it for its tab; no cookie is ever set, so no
// other page on this computer can ride on one. A link's own secret is not
// accepted here.
func (s *Server) authorized(q *http.Request) bool {
	s.tokenMu.Lock()
	token := s.token
	s.tokenMu.Unlock()
	return equalSecret(bearer(q), token)
}

func (s *Server) linkUnspentLocked(secret string) bool {
	return time.Now().Before(s.links[secret]) || s.demo && equalSecret(secret, s.token)
}

// LinkReused reports whether the terminal needs to issue a new link.
func (s *Server) LinkReused() bool {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	return s.token == "" && s.revokedToken != ""
}

const (
	newLinkText   = "To get a new link, choose “Open the Web page” under Actions in Marshal’s own window."
	spentLinkText = "For safety the page opened with this link was signed out. " + newLinkText
	goneLinkText  = "This link is no longer available. " + newLinkText
	openLinkText  = "Open the link Marshal gave you. " + newLinkText
	spentLinkHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Disconnected from Marshal</title></head>
<body><main><h1>Disconnected from Marshal</h1><p>%s</p></main></body></html>`
)

func (s *Server) sessionRequired(w http.ResponseWriter, q *http.Request) string {
	w.Header().Set("WWW-Authenticate", `Bearer realm="marshal-board"`)
	s.tokenMu.Lock()
	revoked := equalSecret(bearer(q), s.revokedToken)
	s.tokenMu.Unlock()
	if revoked {
		w.Header().Set("X-Marshal-Board-Link-Reused", "1")
		return spentLinkText
	}
	return openLinkText
}

// allowRead checks again after a potentially slow read before disclosing data.
func (s *Server) allowRead(w http.ResponseWriter, q *http.Request) bool {
	if s.authorized(q) {
		return true
	}
	deny(w, http.StatusUnauthorized, s.sessionRequired(w, q))
	return false
}

// refusedLink is called under actMu and tokenMu. A replay revokes only
// the bearer issued by that link, even if another session has since opened.
func (s *Server) refusedLink(link string) (used, revoked bool) {
	current, used := s.spent[link]
	if current && s.token != "" {
		s.revokedToken, s.token = s.token, ""
		clear(s.links)
		for prior := range s.spent {
			if len(s.spent) > maxLinks && prior != link {
				delete(s.spent, prior)
			} else {
				s.spent[prior] = false
			}
		}
		return true, true
	}
	return used, false
}

// finishLinkRevocation invalidates access issued through the old bearer.
// The caller holds actMu so new actions cannot race this cleanup.
func (s *Server) finishLinkRevocation() {
	s.previews = nil
	s.spend()
	s.wakeStreams()
	if access := s.review.Load(); access != nil && access.revoke != nil {
		access.revoke()
	}
}

// serveSession trades each link for an API bearer once.
func (s *Server) serveSession(w http.ResponseWriter, q *http.Request) {
	if !s.originAllowed(q.Header.Get("Origin")) {
		refuse(w, http.StatusForbidden, "Open the page from its own link.")
		return
	}
	presented := bearer(q)
	if presented == "" {
		refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
		return
	}
	s.actMu.Lock()
	defer s.actMu.Unlock()
	s.tokenMu.Lock()
	if !s.linkUnspentLocked(presented) {
		used, revoked := s.refusedLink(presented)
		s.tokenMu.Unlock()
		if revoked {
			s.finishLinkRevocation()
		}
		text, code := goneLinkText, "link-unavailable"
		if used {
			text, code = spentLinkText, "link-already-used"
		}
		writeJSON(w, http.StatusGone, Result{Status: "refused", Code: code, Text: text})
		return
	}
	if s.token == "" {
		fresh, err := randomToken(32)
		if err != nil {
			s.tokenMu.Unlock()
			refuse(w, http.StatusServiceUnavailable, "Could not renew the Board session. Try the link again.")
			return
		}
		s.token = fresh
	}
	if !s.demo {
		delete(s.links, presented)
		s.spent[presented] = true
	}
	token := s.token
	s.tokenMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"session": token})
	// The app window's launcher page has done its work.
	go browser.ForgetLink(s.linkURL(presented))
}

// hostAllowed is the DNS-rebinding guard: the Host header must name this
// server exactly.
func (s *Server) hostAllowed(host string) bool {
	return host == "127.0.0.1:"+s.port || host == "localhost:"+s.port
}

// static is the page: it holds no Board data, so it needs no token.
var static = map[string]struct{ name, contentType string }{
	"/":                   {"page/index.html", "text/html; charset=utf-8"},
	"/app.js":             {"page/app.js", "text/javascript; charset=utf-8"},
	"/app.css":            {"page/app.css", "text/css; charset=utf-8"},
	"/console-status.js":  {"page/console-status.js", "text/javascript; charset=utf-8"},
	"/console-status.css": {"page/console-status.css", "text/css; charset=utf-8"},

	"/console-thread-turn.js": {"page/console-thread-turn.js", "text/javascript; charset=utf-8"},
	"/console-thread-find.js": {"page/console-thread-find.js", "text/javascript; charset=utf-8"},
	"/console-marks.js":       {"page/console-marks.js", "text/javascript; charset=utf-8"},
	"/console-living.js":      {"page/console-living.js", "text/javascript; charset=utf-8"},

	"/console-thread.js":       {"page/console-thread.js", "text/javascript; charset=utf-8"},
	"/console-thread.css":      {"page/console-thread.css", "text/css; charset=utf-8"},
	"/console-composer.js":     {"page/console-composer.js", "text/javascript; charset=utf-8"},
	"/console-composer.css":    {"page/console-composer.css", "text/css; charset=utf-8"},
	"/console-conversation.js": {"page/console-conversation.js", "text/javascript; charset=utf-8"},
	"/console-drafts.js":       {"page/console-drafts.js", "text/javascript; charset=utf-8"},
	"/console-sessions.js":     {"page/console-sessions.js", "text/javascript; charset=utf-8"},
	"/console-delivery.js":     {"page/console-delivery.js", "text/javascript; charset=utf-8"},
	"/console-provider.js":     {"page/console-provider.js", "text/javascript; charset=utf-8"},

	"/console-return.js":        {"page/console-return.js", "text/javascript; charset=utf-8"},
	"/console-first.js":         {"page/console-first.js", "text/javascript; charset=utf-8"},
	"/console-first.css":        {"page/console-first.css", "text/css; charset=utf-8"},
	"/console-first-adapter.js": {"page/console-first-adapter.js", "text/javascript; charset=utf-8"},

	"/console-runs.js":              {"page/console-runs.js", "text/javascript; charset=utf-8"},
	"/console-runs.css":             {"page/console-runs.css", "text/css; charset=utf-8"},
	"/console-runs-adapter.js":      {"page/console-runs-adapter.js", "text/javascript; charset=utf-8"},
	"/console-worker.js":            {"page/console-worker.js", "text/javascript; charset=utf-8"},
	"/console-worker.css":           {"page/console-worker.css", "text/css; charset=utf-8"},
	"/console-auto.js":              {"page/console-auto.js", "text/javascript; charset=utf-8"},
	"/console-auto.css":             {"page/console-auto.css", "text/css; charset=utf-8"},
	"/console-auto-adapter.js":      {"page/console-auto-adapter.js", "text/javascript; charset=utf-8"},
	"/console-attention.js":         {"page/console-attention.js", "text/javascript; charset=utf-8"},
	"/console-attention.css":        {"page/console-attention.css", "text/css; charset=utf-8"},
	"/console-attention-adapter.js": {"page/console-attention-adapter.js", "text/javascript; charset=utf-8"},

	"/console-functions.js":         {"page/console-functions.js", "text/javascript; charset=utf-8"},
	"/console-functions.css":        {"page/console-functions.css", "text/css; charset=utf-8"},
	"/console-functions-adapter.js": {"page/console-functions-adapter.js", "text/javascript; charset=utf-8"},

	"/console-architecture.js":         {"page/console-architecture.js", "text/javascript; charset=utf-8"},
	"/console-architecture.css":        {"page/console-architecture.css", "text/css; charset=utf-8"},
	"/console-architecture-adapter.js": {"page/console-architecture-adapter.js", "text/javascript; charset=utf-8"},
	"/console-architecture-review.js":  {"page/console-architecture-review.js", "text/javascript; charset=utf-8"},

	"/console-logs.js":         {"page/console-logs.js", "text/javascript; charset=utf-8"},
	"/console-logs.css":        {"page/console-logs.css", "text/css; charset=utf-8"},
	"/console-logs-adapter.js": {"page/console-logs-adapter.js", "text/javascript; charset=utf-8"},

	"/console-diff.js":          {"page/console-diff.js", "text/javascript; charset=utf-8"},
	"/console-tasks.js":         {"page/console-tasks.js", "text/javascript; charset=utf-8"},
	"/console-tasks.css":        {"page/console-tasks.css", "text/css; charset=utf-8"},
	"/console-tasks-adapter.js": {"page/console-tasks-adapter.js", "text/javascript; charset=utf-8"},

	"/console-health.js":         {"page/console-health.js", "text/javascript; charset=utf-8"},
	"/console-health.css":        {"page/console-health.css", "text/css; charset=utf-8"},
	"/console-health-adapter.js": {"page/console-health-adapter.js", "text/javascript; charset=utf-8"},

	"/console-settings.js":         {"page/console-settings.js", "text/javascript; charset=utf-8"},
	"/console-settings.css":        {"page/console-settings.css", "text/css; charset=utf-8"},
	"/console-settings-adapter.js": {"page/console-settings-adapter.js", "text/javascript; charset=utf-8"},

	"/console-status-controller.js": {"page/console-status-controller.js", "text/javascript; charset=utf-8"},
}

// The Console's own files need no line above: each one in the folder is served.
func init() {
	files, _ := fs.Glob(pageFS, "page/console-*.*")
	for _, name := range files {
		kind := "text/javascript; charset=utf-8"
		if strings.HasSuffix(name, ".css") {
			kind = "text/css; charset=utf-8"
		}
		static[strings.TrimPrefix(name, "page")] = struct{ name, contentType string }{name, kind}
	}
}

func deny(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(text + "\n"))
}

// Handler serves GET requests and POST requests to /api/session and /api/act.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		if !s.hostAllowed(q.Host) {
			deny(w, http.StatusMisdirectedRequest, "This Board answers only at "+s.addr+".")
			return
		}
		if q.URL.Path == "/api/session" {
			if q.Method != http.MethodPost {
				h.Set("Allow", http.MethodPost)
				deny(w, http.StatusMethodNotAllowed, "A link is spent with POST.")
				return
			}
			s.serveSession(w, q)
			return
		}
		if q.URL.Path == problemPreviewPath || q.URL.Path == problemSendPath {
			if q.Method != http.MethodPost {
				h.Set("Allow", http.MethodPost)
				deny(w, http.StatusMethodNotAllowed, "A problem report is previewed and sent with POST.")
				return
			}
			if !s.authorized(q) {
				refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
				return
			}
			s.serveProblem(w, q)
			return
		}
		if strings.HasPrefix(q.URL.Path, reviewDoorPath) {
			if !s.allowRead(w, q) {
				return
			}
			s.serveReviewDoor(w, q)
			return
		}
		if q.URL.Path == "/api/act" {
			if q.Method != http.MethodPost {
				h.Set("Allow", http.MethodPost)
				deny(w, http.StatusMethodNotAllowed, "Actions are sent with POST.")
				return
			}
			if !s.authorized(q) {
				refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
				return
			}
			s.serveAct(w, q)
			return
		}
		if q.URL.Path == conversationPath || q.URL.Path == providerPath || q.URL.Path == picturePath {
			if q.Method != http.MethodPost {
				h.Set("Allow", http.MethodPost)
				deny(w, http.StatusMethodNotAllowed, "The conversation is changed with POST.")
				return
			}
			if !s.authorized(q) {
				refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
				return
			}
			if q.URL.Path != conversationPath {
				s.serveProvider(w, q)
				return
			}
			s.serveConversation(w, q)
			return
		}
		if strings.HasPrefix(q.URL.Path, "/api/act/receipts/") && q.Method == http.MethodGet {
			s.serveReceipt(w, q)
			return
		}
		if q.Method != http.MethodGet {
			h.Set("Allow", http.MethodGet)
			deny(w, http.StatusMethodNotAllowed, "Only GET here; actions go to /api/act.")
			return
		}
		if link := q.URL.Query().Get("t"); q.URL.Path == "/" && link != "" {
			s.actMu.Lock()
			s.tokenMu.Lock()
			unspent := s.linkUnspentLocked(link)
			var used, revoked bool
			if !unspent {
				used, revoked = s.refusedLink(link)
			}
			s.tokenMu.Unlock()
			if revoked {
				s.finishLinkRevocation()
			}
			s.actMu.Unlock()
			if !unspent {
				h.Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusGone)
				text := goneLinkText
				if used {
					text = spentLinkText
				}
				_, _ = fmt.Fprintf(w, spentLinkHTML, text)
				return
			}
		}
		if f, ok := static[q.URL.Path]; ok {
			s.serveFile(w, f.name, f.contentType)
			return
		}
		if q.URL.Path != "/api/architecture" && q.URL.Path != "/api/architecture/review" && q.URL.Path != "/api/board" && q.URL.Path != "/api/events" && q.URL.Path != outputPath && q.URL.Path != diffSourcesPath && q.URL.Path != "/api/details" && q.URL.Path != "/api/details/page" && q.URL.Path != "/api/memory" && q.URL.Path != "/api/memory/record" && q.URL.Path != "/api/report" && q.URL.Path != problemResultsPath && q.URL.Path != workerOutputPath {
			deny(w, http.StatusNotFound, "Not found.")
			return
		}
		if q.URL.Path == "/api/architecture/review" {
			// Keep authorization and disclosure of the review key on the
			// same side of a Board bearer rotation.
			s.actMu.Lock()
			defer s.actMu.Unlock()
		}
		if !s.allowRead(w, q) {
			return
		}
		if q.URL.Path == "/api/architecture" {
			s.serveArchitecture(w, q)
			return
		}
		if q.URL.Path == "/api/architecture/review" {
			s.serveArchitectureReview(w, q)
			return
		}
		if q.URL.Path == "/api/memory" {
			s.serveMemory(w, q)
			return
		}
		if q.URL.Path == "/api/memory/record" {
			s.serveMemoryRecord(w, q)
			return
		}
		if q.URL.Path == "/api/report" {
			s.serveReport(w, q)
			return
		}
		if q.URL.Path == problemResultsPath {
			s.serveProblemResults(w, q)
			return
		}
		if q.URL.Path == workerOutputPath {
			s.serveWorkerOutput(w, q)
			return
		}
		if q.URL.Path == "/api/events" {
			s.serveEvents(w, q)
			return
		}
		if q.URL.Path == outputPath {
			s.serveToolOutput(w, q)
			return
		}
		if q.URL.Path == diffSourcesPath {
			s.serveDiffSources(w, q)
			return
		}
		if q.URL.Path == "/api/details" || q.URL.Path == "/api/details/page" {
			s.serveDetails(w, q)
			return
		}
		body, _, err := s.frame(q.Context())
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(frameWriteTimeout))
		if !s.allowRead(w, q) {
			return
		}
		if err != nil {
			deny(w, http.StatusServiceUnavailable, "The Board frame could not be built.")
			return
		}
		h.Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
	})
}

func (s *Server) serveFile(w http.ResponseWriter, name, contentType string) {
	data, err := fs.ReadFile(pageFS, name)
	if err != nil {
		deny(w, http.StatusNotFound, "Not found.")
		return
	}
	if name == "page/index.html" {
		data = withReleaseNote(data)
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
}

type frameBuild struct {
	done chan struct{}
	err  error
}

// frame waits briefly for the serialized refresh. If a source is busy, the
// last frame is still usable and an empty cache returns a bounded error.
func (s *Server) frame(ctx context.Context) ([]byte, uint64, error) {
	wait, cancel := context.WithTimeout(ctx, frameWait)
	defer cancel()
	for {
		s.frameMu.Lock()
		if s.closed || s.ctx.Err() != nil {
			s.frameMu.Unlock()
			return nil, 0, errors.New("web board: closed")
		}
		if s.lastBody != nil && time.Since(s.lastBuilt) < frameEvery {
			body, seq := s.lastBody, s.seq
			s.frameMu.Unlock()
			return body, seq, nil
		}
		if s.frameBuild == nil {
			s.frameBuild = &frameBuild{done: make(chan struct{})}
			build, revision, epoch := s.frameBuild, s.frameRev, s.epoch
			s.startDetached()
			go func() {
				defer s.finishDetached()
				s.refreshFrame(build, revision, epoch)
			}()
		}
		build := s.frameBuild
		s.frameMu.Unlock()

		select {
		case <-build.done:
			if build.err != nil {
				return s.lastFrame(build.err)
			}
		case <-wait.Done():
			return s.lastFrame(wait.Err())
		case <-s.ctx.Done():
			return nil, 0, s.ctx.Err()
		}
	}
}

func (s *Server) lastFrame(err error) ([]byte, uint64, error) {
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	if s.lastBody != nil {
		return s.lastBody, s.seq, nil
	}
	return nil, 0, err
}

// refreshFrame does source I/O and encoding before taking the publication lock.
func (s *Server) refreshFrame(build *frameBuild, revision, epoch uint64) {
	s.frameMu.Lock()
	renewed := s.renewed
	s.frameMu.Unlock()
	body, key, vitals, err := s.encodeCurrentFrame(epoch)
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	s.frameBuild = nil
	build.err = err
	defer close(build.done)
	if err != nil || s.closed || s.ctx.Err() != nil {
		return
	}
	s.noteVitals(vitals)
	if revision != s.frameRev {
		return
	}
	s.lastBuilt = time.Now()
	if renewed != s.renewed {
		s.lastBuilt = time.Time{} // its settings came too late for this frame
	}
	s.lastBody = body
	if !bytes.Equal(key, s.lastKey) {
		s.lastKey = key
		s.seq++
	}
}

// ConfigureDisplay supplies a cacheable projection for passive reads only.
// Action admission always calls the live source, even immediately after a frame.
func (s *Server) ConfigureDisplay(display func(revision uint64) vm.Board) {
	s.sourceMu.Lock()
	defer s.sourceMu.Unlock()
	s.display = display
}

func (s *Server) encodeCurrentFrame(epoch uint64) (body, key []byte, vitals Vitals, err error) {
	s.frameMu.Lock()
	revision := s.frameRev
	s.frameMu.Unlock()
	b, err := s.build(&revision)
	if err != nil {
		return nil, nil, Vitals{}, err
	}
	f := FromBoard(b)
	f.SettingsActions = s.frameSettings(&revision)
	f.Review = s.reviewForFrame()
	f.Thread, f.Conversation = s.frameConversation()
	if s.sink != nil {
		f.Act = s.mint(f, epoch)
	}
	body, key, err = encodeFrameKeyed(f)
	return body, key, vitalsOf(f.System), err
}

// currentFrame reads the live source for action admission. serveAct holds the
// action lock, so the epoch cannot change between validation and admission.
func (s *Server) currentFrame() (Frame, uint64, error) {
	b, err := s.build(nil)
	if err != nil {
		return Frame{}, 0, err
	}
	frame := FromBoard(b)
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	if s.closed || s.ctx.Err() != nil {
		return Frame{}, 0, errors.New("web board: closed")
	}
	return frame, s.epoch, nil
}

func (s *Server) invalidateFrame() {
	s.frameMu.Lock()
	s.frameRev++
	s.lastBody = nil
	s.frameMu.Unlock()
}

// renewFrame has the next frame built now, also when one is being built, and
// gives it to the open pages.
func (s *Server) renewFrame() {
	s.frameMu.Lock()
	s.lastBuilt = time.Time{}
	s.renewed++
	s.frameMu.Unlock()
	s.wakeStreams()
}

// build calls the source; a panic in it is a failed frame, never a crash of
// the Board process.
func (s *Server) build(displayRevision *uint64) (b vm.Board, err error) {
	s.sourceMu.Lock()
	defer s.sourceMu.Unlock()
	if s.ctx.Err() != nil {
		return b, s.ctx.Err()
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("web board frame: %v", r)
		}
	}()
	if displayRevision != nil && s.display != nil {
		return s.display(*displayRevision), nil
	}
	return s.source(), nil
}

// subscribe registers an event stream and starts the producer when it is
// the first. ok is false when too many streams are open.
func (s *Server) subscribe() (chan struct{}, bool) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if len(s.subs) >= maxStreams {
		return nil, false
	}
	ch := make(chan struct{}, 1)
	s.subs[ch] = struct{}{}
	if !s.running {
		s.running = true
		go s.produce()
	}
	return ch, true
}

// OpenBrowsers is the number of pages that show the Board now. A page that is
// hidden keeps its stream; one that reloads has none for a moment.
func (s *Server) OpenBrowsers() int {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	return len(s.subs)
}

func (s *Server) unsubscribe(ch chan struct{}) {
	s.subMu.Lock()
	delete(s.subs, ch)
	s.subMu.Unlock()
}

// produce backs off after an unchanged frame. During activity it
// wakes the streams when what it shows changed, and at most every
// vitalsEvery when only the host gauges changed. It stops with the last
// stream.
func (s *Server) produce() {
	t := time.NewTicker(frameEvery)
	defer t.Stop()
	var sent uint64
	vitalsAt := time.Now()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
		s.subMu.Lock()
		if len(s.subs) == 0 {
			s.running = false
			s.subMu.Unlock()
			return
		}
		s.subMu.Unlock()
		_, seq, err := s.frame(s.ctx)
		changed := err == nil && seq != sent
		vitals := s.publishVitals(&vitalsAt)
		if changed {
			t.Reset(frameEvery)
			sent = seq
		} else {
			t.Reset(time.Second)
		}
		if changed || vitals {
			s.wakeStreams()
		}
	}
}

func (s *Server) wakeStreams() {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default: // the stream has a wake-up waiting already
		}
	}
}

// writeEvent writes one Server-Sent Event carrying a frame.
func writeEvent(w http.ResponseWriter, seq uint64, body []byte) error {
	var buf bytes.Buffer
	buf.WriteString("id: ")
	buf.WriteString(strconv.FormatUint(seq, 10))
	buf.WriteString("\nevent: board\ndata: ")
	// The JSON encoder never writes a raw newline, so the frame is one
	// data line.
	buf.Write(bytes.ReplaceAll(body, []byte("\n"), nil))
	buf.WriteString("\n\n")
	_, err := w.Write(buf.Bytes())
	return err
}

func (s *Server) serveEvents(w http.ResponseWriter, q *http.Request) {
	if _, ok := w.(http.Flusher); !ok {
		deny(w, http.StatusInternalServerError, "Streaming is not supported.")
		return
	}
	ch, ok := s.subscribe()
	if !ok {
		deny(w, http.StatusServiceUnavailable, "Too many Board pages are open.")
		return
	}
	defer s.unsubscribe(ch)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Connection", "keep-alive")
	writer := http.NewResponseController(w)
	write := func(send func() error) error {
		_ = writer.SetWriteDeadline(time.Now().Add(frameWriteTimeout))
		defer writer.SetWriteDeadline(time.Time{})
		if err := send(); err != nil {
			return err
		}
		return writer.Flush()
	}
	checkAccess := func() bool { return s.authorized(q) }
	if err := write(func() error {
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte("retry: 2000\n\n"))
		return err
	}); err != nil {
		return
	}
	if !checkAccess() {
		return
	}
	var sent uint64
	sentVitals, _ := s.publishedVitals()
	if body, seq, err := s.frame(q.Context()); err == nil {
		if !checkAccess() || write(func() error { return writeEvent(w, seq, body) }) != nil {
			return
		}
		sent = seq
	}
	beat := time.NewTicker(heartbeatEvery)
	defer beat.Stop()
	for {
		select {
		case <-q.Context().Done():
			return
		case <-s.ctx.Done():
			return
		case <-beat.C:
			if !checkAccess() {
				return
			}
			if err := write(func() error {
				_, err := w.Write([]byte(": heartbeat\n\n"))
				return err
			}); err != nil {
				return
			}
		case <-ch:
			if !checkAccess() {
				return
			}
			if body, seq, err := s.frame(q.Context()); err == nil && seq != sent {
				sent = seq
				if !checkAccess() || write(func() error { return writeEvent(w, seq, body) }) != nil {
					return
				}
			}
			if seq, body := s.publishedVitals(); seq != sentVitals {
				sentVitals = seq
				if !checkAccess() || write(func() error { return writeVitals(w, body) }) != nil {
					return
				}
			}
		}
	}
}
