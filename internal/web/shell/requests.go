package shell

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// SayMax is the longest message a pressed "say" takes, in characters. The
	// page sends a longer one through the conversation's own requests.
	SayMax = 2000

	maxActBody  = 64 << 10
	maxTalkBody = 1 << 20
	maxFileBody = 25 << 20
	maxCopyBody = 4 << 30
	maxStreams  = 16
	// A browser opens at most six connections to one address, and each page keeps one for
	// its stream. With more pages than this the ones that nobody sees give theirs back:
	// otherwise nothing that is sent would leave any page.
	roomStreams    = 4
	heartbeatEvery = 15 * time.Second
	writeTimeout   = 10 * time.Second

	policy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
		"object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

func answer(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func refuse(w http.ResponseWriter, status int, text string) {
	answer(w, status, Reply{Status: "refused", Text: text})
}

func deny(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(text + "\n"))
}

func (s *Server) ownOrigin(q *http.Request) bool {
	origin := q.Header.Get("Origin")
	return origin == "http://127.0.0.1:"+s.port || origin == "http://localhost:"+s.port
}

// ownPage reports whether a change comes from Marshal's own page.
func (s *Server) ownPage(q *http.Request) bool {
	site := q.Header.Get("Sec-Fetch-Site")
	return s.ownOrigin(q) && (site == "" || site == "same-origin")
}

func (s *Server) serve(w http.ResponseWriter, q *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", policy)
	// A foreign name that leads here is not this page.
	if q.Host != "127.0.0.1:"+s.port && q.Host != "localhost:"+s.port {
		deny(w, http.StatusMisdirectedRequest, "Marshal answers only at 127.0.0.1:"+s.port+".")
		return
	}
	if s.site.TrustOnly && strings.HasPrefix(q.URL.Path, "/api/") {
		switch q.URL.Path {
		case "/api/session", "/api/again", "/api/link", "/api/do", "/api/events", "/api/board":
		default:
			refuse(w, http.StatusForbidden, "Open the folder first.")
			return
		}
	}
	var post func(http.ResponseWriter, *http.Request)
	switch q.URL.Path {
	case "/api/session":
		post = s.serveSession
	case "/api/again":
		post = s.serveAgain
	case "/api/act":
		post = s.signedIn(s.serveAct)
	case "/api/conversation", "/api/conversation/provider":
		post = s.signedIn(s.serveTalk)
	case "/api/do":
		post = s.signedIn(s.serveDo)
	case "/api/link":
		post = s.signedIn(s.serveLink)
	case "/api/conversation/file":
		post = s.signedIn(s.serveFile)
	case "/api/copies":
		post = s.signedIn(s.serveCopy)
	}
	if post != nil {
		if q.Method != http.MethodPost {
			h.Set("Allow", http.MethodPost)
			deny(w, http.StatusMethodNotAllowed, "This is sent with POST.")
			return
		}
		post(w, q)
		return
	}
	if q.Method != http.MethodGet {
		h.Set("Allow", http.MethodGet)
		deny(w, http.StatusMethodNotAllowed, "Only GET here.")
		return
	}
	// The page itself holds nothing of the user, so it needs no session.
	if f, ok := s.files[q.URL.Path]; ok {
		h.Set("Content-Type", f.kind)
		// The page spends its link itself (serveSession) and says what is wrong
		// with it: only then is it known which browser asks.
		if link := q.URL.Query().Get("t"); q.URL.Path == "/" && link != "" && !s.good(link) {
			w.WriteHeader(http.StatusGone)
		}
		_, _ = w.Write(f.data)
		return
	}
	if !strings.HasPrefix(q.URL.Path, "/api/") {
		deny(w, http.StatusNotFound, "Not found.")
		return
	}
	if !s.allowRead(w, q) {
		return
	}
	switch q.URL.Path {
	case "/api/events":
		s.serveEvents(w, q)
	case "/api/board":
		body, err := s.frame()
		if !s.allowRead(w, q) {
			return
		}
		if err != nil {
			deny(w, http.StatusServiceUnavailable, "The page could not be drawn.")
			return
		}
		h.Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
	default:
		value, found := s.site.Read(q.URL.Path, q.URL.Query())
		if d, is := value.(Download); is {
			defer d.Close()
			if !s.allowRead(w, q) {
				return
			}
			h.Set("Content-Type", "application/octet-stream")
			h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Name}))
			if _, err := io.Copy(w, d); err != nil {
				// The browser must not keep half a file as a whole one.
				panic(http.ErrAbortHandler)
			}
			return
		}
		if !s.allowRead(w, q) {
			return
		}
		switch {
		case !found:
			deny(w, http.StatusNotFound, "Not found.")
		case value == nil:
			w.WriteHeader(http.StatusNoContent)
		default:
			answer(w, http.StatusOK, value)
		}
	}
}

// allowRead is asked again after a slow read, before anything is told.
func (s *Server) allowRead(w http.ResponseWriter, q *http.Request) bool {
	if s.authorized(q) {
		return true
	}
	deny(w, http.StatusUnauthorized, s.sessionRequired(w, q))
	return false
}

// signedIn lets a change through only from the page itself.
func (s *Server) signedIn(next func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, q *http.Request) {
		if !s.authorized(q) {
			refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
			return
		}
		if !s.ownPage(q) {
			refuse(w, http.StatusForbidden, "Actions are taken only from Marshal's own page.")
			return
		}
		// Section presses identify the removal request in their body.
		if q.URL.Path != "/api/do" {
			if !s.beginOrder(w, false) {
				return
			}
			defer s.endOrder()
		}
		next(w, q)
	}
}

const removingMessage = "Marshal is being removed."

func (s *Server) beginOrder(w http.ResponseWriter, uninstall bool) bool {
	s.mu.Lock()
	blocked := s.removing || s.removed.Load()
	if !blocked && !uninstall {
		s.orders++
	}
	s.mu.Unlock()
	if blocked {
		refuse(w, http.StatusOK, removingMessage)
	}
	return !blocked
}

func (s *Server) endOrder() {
	s.mu.Lock()
	s.orders--
	s.mu.Unlock()
}

// body reads a whole request body, or answers why not.
func (s *Server) body(w http.ResponseWriter, q *http.Request, limit int64) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, q.Body, limit))
	if err == nil {
		if !s.authorized(q) {
			refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
			return nil, false
		}
		return data, true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		refuse(w, http.StatusRequestEntityTooLarge, "This is too large.")
	} else {
		refuse(w, http.StatusBadRequest, "The request could not be read.")
	}
	return nil, false
}

func (s *Server) jsonBody(w http.ResponseWriter, q *http.Request, limit int64) ([]byte, bool) {
	if kind, _, err := mime.ParseMediaType(q.Header.Get("Content-Type")); err != nil || kind != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "Send this as application/json.")
		return nil, false
	}
	data, ok := s.body(w, q, limit)
	if ok && !utf8.Valid(data) {
		refuse(w, http.StatusBadRequest, "The request could not be read.")
		return nil, false
	}
	return data, ok
}

// press is a pressed button as the page sends it. Card names the question.
type press struct {
	Action string `json:"action"`
	Card   string `json:"card"`
	Token  string `json:"token"`
	Text   string `json:"text"`
	Choice string `json:"choice"`
	Value  string `json:"value"`
}

func (s *Server) serveAct(w http.ResponseWriter, q *http.Request) {
	data, ok := s.jsonBody(w, q, maxActBody)
	if !ok {
		return
	}
	var p press
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil || dec.Decode(new(any)) != io.EOF {
		refuse(w, http.StatusBadRequest, "The action could not be read.")
		return
	}
	action := p.Action
	switch p.Action {
	case "say":
		if utf8.RuneCountInString(p.Text) > SayMax {
			refuse(w, http.StatusRequestEntityTooLarge, "The message is too long: at most "+strconv.Itoa(SayMax)+" characters.")
			return
		}
	case "decide":
		action = "choice:" + p.Choice + "/" + p.Value
	default:
		refuse(w, http.StatusBadRequest, "The action could not be read.")
		return
	}
	s.actMu.Lock()
	defer s.actMu.Unlock()
	card := s.site.Card()
	if p.Action == "decide" && strings.HasPrefix(p.Value, "ask:") && p.Card != card {
		refuse(w, http.StatusConflict, "This question is no longer open.")
		return
	}
	if !s.authorized(q) || p.Card != card || !hmac.Equal([]byte(p.Token), []byte(s.sign(card, action))) {
		refuse(w, http.StatusConflict, "The page has changed since then. Look again and press once more.")
		return
	}
	reply := s.site.Act(p.Action, card, p.Value, p.Text)
	s.spend()
	answer(w, http.StatusOK, reply)
}

// sign makes the token of one button. It holds for this card and until the next
// accepted action.
func (s *Server) sign(card, action string) string {
	s.mu.Lock()
	epoch := s.epoch
	s.mu.Unlock()
	mac := hmac.New(sha256.New, s.actKey)
	fmt.Fprintf(mac, "%s\x00%d\x00%s", card, epoch, action)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) serveTalk(w http.ResponseWriter, q *http.Request) {
	data, ok := s.jsonBody(w, q, maxTalkBody)
	if !ok {
		return
	}
	part := "conversation"
	if q.URL.Path != "/api/conversation" {
		part = "provider"
	}
	answer(w, http.StatusOK, s.site.Talk(q.Context(), part, data))
}

func (s *Server) serveDo(w http.ResponseWriter, q *http.Request) {
	if data, ok := s.jsonBody(w, q, maxTalkBody); ok {
		// Uninstall itself calls Removing through the owner.
		var press struct{ Section, Action string }
		uninstall := json.Unmarshal(data, &press) == nil && press.Section == "install" && press.Action == "uninstall"
		if !s.beginOrder(w, uninstall) {
			return
		}
		if !uninstall {
			defer s.endOrder()
		}
		answer(w, http.StatusOK, s.site.Do(data))
	}
}

// serveLink gives the page a link for another browser, so that nobody has to go
// back to the terminal for one.
func (s *Server) serveLink(w http.ResponseWriter, _ *http.Request) {
	link, err := s.Link()
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "The link could not be made. Press again.")
		return
	}
	answer(w, http.StatusOK, map[string]string{"status": "done", "link": link})
}

// serveFile takes a file of any kind. A page that is not Marshal's own is
// refused before, by its origin.
func (s *Server) serveFile(w http.ResponseWriter, q *http.Request) {
	data, ok := s.body(w, q, maxFileBody)
	if !ok {
		return
	}
	kind, _, _ := mime.ParseMediaType(q.Header.Get("Content-Type"))
	query := q.URL.Query()
	answer(w, http.StatusOK, s.site.Attach(query.Get("conversation"), query.Get("request"), kind, query.Get("name"), data))
}

// serveCopy takes a saved copy. It can be large, so it is passed on as it comes.
func (s *Server) serveCopy(w http.ResponseWriter, q *http.Request) {
	if q.ContentLength > maxCopyBody {
		refuse(w, http.StatusRequestEntityTooLarge, "This saved copy is too large.")
		return
	}
	source := copyBody{http.MaxBytesReader(w, q.Body, maxCopyBody), func() bool { return s.authorized(q) }}
	result := s.site.Take(source)
	if !s.authorized(q) {
		refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
		return
	}
	answer(w, http.StatusOK, result)
}

// A streamed copy can lose its session while the next chunk is on its way.
type copyBody struct {
	source  io.Reader
	allowed func() bool
}

func (c copyBody) Read(buf []byte) (int, error) {
	n, err := c.source.Read(buf)
	if !c.allowed() {
		return 0, errors.New("This page is no longer signed in.")
	}
	if err != nil && err != io.EOF {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return 0, errors.New("This saved copy is too large.")
		}
		return 0, errors.New("The saved copy could not be read.")
	}
	return n, err
}

func (s *Server) closingFrame() string {
	if s.removed.Load() {
		return `{"v":1,"closing":true,"removed":true}`
	}
	return `{"v":1,"closing":true}`
}

func (s *Server) frame() ([]byte, error) {
	if s.closing.Load() {
		return []byte(s.closingFrame()), nil
	}
	return s.board()
}

func (s *Server) board() ([]byte, error) {
	frame := s.site.Frame(s.sign)
	s.mu.Lock()
	if s.removing {
		frame["removing"] = removingMessage
	}
	s.mu.Unlock()
	return json.Marshal(frame)
}

const restEvent = "event: rest\ndata: {}\n\n"

func (s *Server) subscribe() (changed, rest chan struct{}, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.streams) >= maxStreams {
		return nil, nil, false
	}
	if len(s.streams) >= roomStreams {
		for _, other := range s.streams {
			select {
			case other <- struct{}{}:
			default: // it is asked already
			}
		}
	}
	changed, rest = make(chan struct{}, 1), make(chan struct{}, 1)
	s.streams[changed] = rest
	return changed, rest, true
}

// frameGap is how long the stream rests after a frame, so that a page is not drawn all the
// time. A frame has the whole conversation in it: a long one takes longer to draw.
func frameGap(size int) time.Duration {
	return min(50*time.Millisecond+time.Duration(size>>11)*time.Millisecond, 200*time.Millisecond)
}

// crowded reports whether so many pages are open that some have to rest.
func (s *Server) crowded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.streams) > roomStreams
}

// serveEvents sends the frame now and after every change, many times a second while a
// short conversation is told and at least five times in a long one. "rest" asks the page to give
// its stream back while nobody sees it.
func (s *Server) serveEvents(w http.ResponseWriter, q *http.Request) {
	ch, rests, ok := s.subscribe()
	if !ok {
		deny(w, http.StatusServiceUnavailable, "Too many pages of Marshal are open.")
		return
	}
	defer func() {
		s.mu.Lock()
		delete(s.streams, ch)
		s.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Connection", "keep-alive")
	out := http.NewResponseController(w)
	// Access can be taken back while the stream is open.
	write := func(text string) bool {
		if !s.authorized(q) {
			return false
		}
		_ = out.SetWriteDeadline(time.Now().Add(writeTimeout))
		defer func() { _ = out.SetWriteDeadline(time.Time{}) }()
		if _, err := io.WriteString(w, text); err != nil {
			return false
		}
		return out.Flush() == nil
	}
	if !write("retry: 2000\n\n") {
		return
	}
	// Close may cancel the stream during the gap before the next frame.
	defer func() {
		if s.closing.Load() {
			write("event: board\ndata: " + s.closingFrame() + "\n\n")
		}
	}()
	beat := time.NewTicker(heartbeatEvery)
	defer beat.Stop()
	for seq := 1; !s.closing.Load(); seq++ {
		data, err := s.board()
		if err != nil || !write(fmt.Sprintf("id: %d\nevent: board\ndata: %s\n\n", seq, data)) {
			return
		}
		rest := time.NewTimer(frameGap(len(data)))
		select {
		case <-q.Context().Done():
			rest.Stop()
			return
		case <-rest.C:
		}
		for waiting := true; waiting; {
			select {
			case <-q.Context().Done():
				return
			case <-beat.C:
				// A page that was looked at when it was asked can be out of sight by now.
				said := ": heartbeat\n\n"
				if s.crowded() {
					said = restEvent
				}
				if !write(said) {
					return
				}
			case <-rests:
				if !write(restEvent) {
					return
				}
			case <-ch:
				waiting = false
			}
		}
	}
}
