package shell

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	linkLifetime = 5 * time.Minute
	maxLinks     = 64
)

// Server is the local server of the Web window.
type Server struct {
	site   Site
	files  map[string]file
	port   string
	http   *http.Server
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	stop   sync.Once

	// actMu lets one action through at a time.
	actMu  sync.Mutex
	actKey []byte

	mu      sync.Mutex
	epoch   uint64               // rises with every accepted action, so that a button works once
	token   string               // the bearer of the open pages; empty after a link was used twice
	revoked string               // the last bearer that was taken back
	links   map[string]time.Time // unused one-time links and their end
	spent   map[string]bool      // used links; true for the ones that gave out the present bearer
	streams map[chan struct{}]struct{}
}

// Start listens on 127.0.0.1. Port 0 takes a free one.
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
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("the Web page could not start: %w", err)
	}
	_, taken, _ := net.SplitHostPort(ln.Addr().String())
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		site: site, files: files, port: taken, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		actKey: actKey, token: token,
		links: map[string]time.Time{}, spent: map[string]bool{}, streams: map[chan struct{}]struct{}{},
	}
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
	return "http://127.0.0.1:" + s.port + "/?t=" + link, nil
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

// refusedLink needs mu. A link that is used a second time signs out the page it
// opened: somebody else may have seen it.
func (s *Server) refusedLink(link string) (used, revoked bool) {
	current, used := s.spent[link]
	if !current || s.token == "" {
		return used, false
	}
	s.revoked, s.token = s.token, ""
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

// spend makes every button drawn so far stale.
func (s *Server) spend() {
	s.mu.Lock()
	s.epoch++
	s.mu.Unlock()
	s.Wake()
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
	return openLinkText
}

// serveSession trades a link for the bearer, once.
func (s *Server) serveSession(w http.ResponseWriter, q *http.Request) {
	if !s.ownOrigin(q) {
		refuse(w, http.StatusForbidden, "Open the page from its own link.")
		return
	}
	link := bearer(q)
	if link == "" {
		refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
		return
	}
	s.actMu.Lock()
	defer s.actMu.Unlock()
	fresh, err := randomToken()
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "Could not open the page. Try the link again.")
		return
	}
	s.mu.Lock()
	if !s.unspent(link) {
		used, revoked := s.refusedLink(link)
		s.mu.Unlock()
		if revoked {
			s.spend()
		}
		text, code := goneLinkText, "link-unavailable"
		if used {
			text, code = spentLinkText, "link-already-used"
		}
		answer(w, http.StatusGone, map[string]string{"status": "refused", "code": code, "text": text})
		return
	}
	if s.token == "" {
		s.token = fresh
	}
	delete(s.links, link)
	s.spent[link] = true
	token := s.token
	s.mu.Unlock()
	answer(w, http.StatusOK, map[string]string{"session": token})
}

// refusedPage answers the page's address with a link that is not good any more,
// and reports whether it did.
func (s *Server) refusedPage(w http.ResponseWriter, link string) bool {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	s.mu.Lock()
	if s.unspent(link) {
		s.mu.Unlock()
		return false
	}
	used, revoked := s.refusedLink(link)
	s.mu.Unlock()
	if revoked {
		s.spend()
	}
	text := goneLinkText
	if used {
		text = spentLinkText
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	_, _ = fmt.Fprintf(w, spentLinkHTML, text)
	return true
}
