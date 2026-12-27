package shell

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	linkLifetime = 5 * time.Minute
	maxLinks     = 64
)

// Server is the local server of the Web window.
type Server struct {
	site    Site
	files   map[string]file
	port    string
	number  int // the port
	http    *http.Server
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	stop    sync.Once
	closing atomic.Bool
	removed atomic.Bool

	// actMu lets one action through at a time.
	actMu  sync.Mutex
	actKey []byte

	keeping sync.Mutex // held while the door is kept, so that the newest is kept last

	mu       sync.Mutex
	orders   int
	removing bool
	epoch    uint64                          // rises with every accepted action, so that a button works once
	token    string                          // the bearer of the open pages; empty after a link was used twice
	revoked  string                          // the last bearer that was taken back
	links    map[string]time.Time            // unused one-time links and their end
	keys     []string                        // hashes, one for each browser that opened a link; its key opens the page again
	spent    map[string]string               // used links and the key of the browser that used it; empty once that is signed out
	streams  map[chan struct{}]chan struct{} // what says that something changed, and what asks the page to rest
}

// Start listens on 127.0.0.1. Port 0 takes the one of the last time, so that an
// open page finds Marshal again, or a free one.
func Start(port int, site Site) (*Server, error) {
	files, err := pageFiles(append([]fs.FS{own}, site.Files...))
	if err != nil {
		return nil, err
	}
	token, err := randomToken()
	if err != nil {
		return nil, err
	}
	actKey := make([]byte, 32)
	if _, err := rand.Read(actKey); err != nil {
		return nil, err
	}
	before, _ := site.Door.read()
	listen := func(port int) (net.Listener, error) {
		return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	}
	var ln net.Listener
	if port == 0 && before.Port > 0 && before.Port < 1<<16 {
		ln, _ = listen(before.Port)
	}
	if ln == nil {
		ln, err = listen(port)
	}
	if errors.Is(err, os.ErrPermission) {
		return nil, errors.New("the Web page could not start, because this place does not let programs open a page on this computer. Start Marshal in an ordinary terminal window")
	}
	if err != nil {
		return nil, errors.New("The Web page could not start at this address. It may already be in use.")
	}
	_, taken, _ := net.SplitHostPort(ln.Addr().String())
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		site: site, files: files, port: taken, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		actKey: actKey, token: token,
		links: map[string]time.Time{}, keys: before.Keys, spent: map[string]string{}, streams: map[chan struct{}]chan struct{}{},
	}
	s.number, _ = strconv.Atoi(taken)
	// No read or write timeout: the event stream is long-lived. The end of the
	// base context ends every stream.
	s.http = &http.Server{
		Handler:           http.HandlerFunc(s.serve),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		defer close(s.done)
		_ = s.http.Serve(ln)
	}()
	return s, nil
}

// Removing excludes new orders before the caller checks for running work.
func (s *Server) Removing() bool {
	s.mu.Lock()
	if s.orders != 0 || s.removing || s.closing.Load() {
		s.mu.Unlock()
		return false
	}
	s.removing = true
	s.mu.Unlock()
	s.Wake()
	return true
}

// RemovalFailed opens the window to orders again.
func (s *Server) RemovalFailed() {
	s.mu.Lock()
	s.removing = false
	s.mu.Unlock()
	s.Wake()
}

// Removed keeps the reason for closing even if Closing follows.
func (s *Server) Removed() {
	s.removed.Store(true)
	s.Closing()
}

// Closing gives current and polling pages a final snapshot.
func (s *Server) Closing() {
	s.closing.Store(true)
	s.Wake()
}

// Close ends every open stream and stops the server.
func (s *Server) Close() {
	s.stop.Do(func() {
		s.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.http.Shutdown(ctx); err != nil {
			_ = s.http.Close()
		}
		<-s.done
	})
}

// Wake tells every open page that there is something new to draw.
func (s *Server) Wake() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.streams {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func equalSecret(a, b string) bool {
	return a != "" && len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func bearer(q *http.Request) string {
	v, ok := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return v
}

// Link is a fresh address of the page. It opens one browser tab, once, within
// five minutes.
func (s *Server) Link() (string, error) {
	select {
	case <-s.ctx.Done():
		return "", errors.New("the Web page is closed")
	default:
	}
	link, err := randomToken()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offer(link)
	return "http://127.0.0.1:" + s.port + "/?t=" + link, nil
}

// offer makes link good for one page. It needs mu.
func (s *Server) offer(link string) {
	now := time.Now()
	var oldest string
	for secret, end := range s.links {
		if !now.Before(end) {
			delete(s.links, secret)
		} else if oldest == "" || end.Before(s.links[oldest]) {
			oldest = secret
		}
	}
	if len(s.links) >= maxLinks {
		delete(s.links, oldest)
	}
	s.links[link] = now.Add(linkLifetime)
}

// serveAgain gives a fresh link to a browser that opened the page with a link
// before. It shows this with the key it got then: being on this computer is not
// enough, because so is every other program and user of it. Another start of Marshal
// in the same project may ask too; see LinkOfRunning.
func (s *Server) serveAgain(w http.ResponseWriter, q *http.Request) {
	if !s.ownPage(q) {
		refuse(w, http.StatusForbidden, "Actions are taken only from Marshal's own page.")
		return
	}
	link, err := randomToken()
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "The page could not be opened again.")
		return
	}
	asked := s.site.Door.asks(bearer(q))
	s.mu.Lock()
	known := asked || s.known(bearer(q))
	if known {
		s.offer(link)
	}
	s.mu.Unlock()
	if !known {
		refuse(w, http.StatusUnauthorized, signedOutText)
		return
	}
	// Without the host: the page may be open at localhost.
	answer(w, http.StatusOK, map[string]string{"link": "/?t=" + link})
}

// authorized reports whether the request carries the bearer a page gets for its
// link. No cookie is ever set, so no other page can ride on one.
func (s *Server) authorized(q *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return equalSecret(bearer(q), s.token)
}

// unspent needs mu.
func (s *Server) unspent(link string) bool { return time.Now().Before(s.links[link]) }

func (s *Server) good(link string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unspent(link)
}

// refusedLink needs mu. A link that is used a second time signs out every page,
// and no browser can open the page again by itself: somebody else may have been
// the first to use it. Only the browser that opened this very link is known by
// its key, and nothing happens then.
func (s *Server) refusedLink(link, key string) (used, revoked bool) {
	opened, used := s.spent[link]
	if opened == "" || equalSecret(opened, key) {
		return used, false
	}
	s.revoked, s.token = s.token, ""
	clear(s.links)
	s.keys = nil
	for prior := range s.spent {
		if len(s.spent) > maxLinks && prior != link {
			delete(s.spent, prior)
		} else {
			s.spent[prior] = ""
		}
	}
	return true, true
}

// spend makes every button drawn so far stale.
func (s *Server) spend() {
	s.mu.Lock()
	s.epoch++
	s.mu.Unlock()
	s.Wake()
}

// What a page without a session says. The page itself adds the way back: its
// button, or that Marshal has to be started again.
const (
	spentLinkText = "This link was used before, so the page it opened was signed out for safety."
	ownLinkText   = "This link was already used."
	goneLinkText  = "This link is used up or too old."
	signedOutText = "This page is not signed in."
)

// SessionDigest identifies the current session without granting access.
func (s *Server) SessionDigest() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" {
		return ""
	}
	return hashed(s.token)
}

// sessionRequired sets the headers of a 401 and returns its text.
func (s *Server) sessionRequired(w http.ResponseWriter, q *http.Request) string {
	w.Header().Set("WWW-Authenticate", `Bearer realm="marshal-board"`)
	s.mu.Lock()
	revoked := equalSecret(bearer(q), s.revoked)
	s.mu.Unlock()
	if revoked {
		w.Header().Set("X-Marshal-Board-Link-Reused", "1")
		return spentLinkText
	}
	if previous := s.site.PreviousSession; previous != "" && equalSecret(previous, hashed(bearer(q))) {
		w.Header().Set("X-Marshal-Restart", "1")
	}
	return signedOutText
}

// keyHeader carries the browser's key when a link is opened.
const keyHeader = "X-Marshal-Board-Key"

// serveSession trades a link for the bearer, once. With it comes the key that
// opens the page again later; a browser that has one keeps it.
func (s *Server) serveSession(w http.ResponseWriter, q *http.Request) {
	if !s.ownOrigin(q) {
		refuse(w, http.StatusForbidden, "Open the page from its own link.")
		return
	}
	link, key := bearer(q), q.Header.Get(keyHeader)
	if link == "" {
		refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
		return
	}
	s.actMu.Lock()
	defer s.actMu.Unlock()
	fresh, err := randomToken()
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "Could not open the page.")
		return
	}
	freshKey, err := randomToken()
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "Could not open the page.")
		return
	}
	s.mu.Lock()
	if !s.unspent(link) {
		used, revoked := s.refusedLink(link, key)
		again := s.known(key)
		s.mu.Unlock()
		var warning string
		if revoked {
			s.spend()
			warning = s.remember()
		}
		text, code := goneLinkText, "link-unavailable"
		switch {
		case revoked:
			text, code = strings.TrimSpace(spentLinkText+" "+warning), "link-already-used"
		case used:
			text, code = ownLinkText, "link-already-used"
		}
		answer(w, http.StatusGone, map[string]any{"status": "refused", "code": code, "text": text, "again": again})
		return
	}
	if s.token == "" {
		s.token = fresh
	}
	if !s.known(key) {
		key = freshKey
		s.admit(key)
	}
	delete(s.links, link)
	s.spent[link] = key
	token := s.token
	s.mu.Unlock()
	warning := s.remember()
	answer(w, http.StatusOK, map[string]string{"session": token, "again": key, "warning": warning})
}
