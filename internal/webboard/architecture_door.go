package webboard

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The page draws the review of an architecture itself. The review keeps its
// own server, state and rules; the Board only passes on what the page asks,
// at its own address, with the review's answer as it is.
//
//	GET  /api/architecture/review/<name>?key=<review>  what the review tells
//	POST /api/architecture/review/act?key=<review>     one operation on it
const (
	reviewDoorPath    = "/api/architecture/review/"
	reviewActPath     = reviewDoorPath + "act"
	reviewDoorBody    = 1_000_000
	reviewDoorTimeout = 60 * time.Second
)

// reviewDoorReads are the addresses of the review that can be read, with the
// arguments each of them takes.
var reviewDoorReads = map[string][]string{
	"builders": nil, "design": nil, "conformance": nil,
	"history": {"revision"}, "workspace": {"revision"}, "codeview": {"part", "dir"},
}

// reviewDoorClient speaks to the review on this machine only: no proxy and no
// redirect. Reading code and accepting can take longer than reading a state.
var reviewDoorClient = &http.Client{
	Timeout:       reviewDoorTimeout,
	Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// serveReviewDoor passes one request of the page to the live review.
func (s *Server) serveReviewDoor(w http.ResponseWriter, q *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	say := func(status int, text string) { writeJSON(w, status, map[string]string{"error": text}) }
	acts := q.URL.Path == reviewActPath
	name := strings.TrimPrefix(q.URL.Path, reviewDoorPath)
	arguments, reads := reviewDoorReads[name]
	origin := q.Header.Get("Origin")
	switch {
	case !acts && !reads:
		say(http.StatusNotFound, "Not found.")
		return
	case acts && q.Method != http.MethodPost || !acts && q.Method != http.MethodGet:
		say(http.StatusMethodNotAllowed, "This is not how the review is asked.")
		return
	// An operation is taken only from the Board's own page, as every action is.
	case (acts || origin != "") && !s.originAllowed(origin):
		say(http.StatusForbidden, "Open the Board from its own origin.")
		return
	}
	if sites := q.Header.Values("Sec-Fetch-Site"); len(sites) != 0 && (len(sites) != 1 || sites[0] != "same-origin") {
		say(http.StatusForbidden, "Open the Board from its own origin.")
		return
	}
	var body []byte
	path := "/api/review"
	if acts {
		if mt, _, err := mime.ParseMediaType(q.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			say(http.StatusUnsupportedMediaType, "Send the action as application/json.")
			return
		}
		var err error
		if body, err = io.ReadAll(http.MaxBytesReader(w, q.Body, reviewDoorBody)); err != nil || len(body) == 0 {
			say(http.StatusBadRequest, "The action could not be read.")
			return
		}
	} else {
		asked := url.Values{}
		for key, values := range q.URL.Query() {
			if slices.Contains(arguments, key) {
				asked[key] = values
			}
		}
		path = "/api/" + name
		if len(asked) > 0 {
			path += "?" + asked.Encode()
		}
	}

	// The session and the review are taken together, so that a session that
	// was ended meanwhile reaches nothing.
	s.actMu.Lock()
	allowed := s.authorized(q)
	address, _, live := s.liveReview()
	s.actMu.Unlock()
	if !allowed {
		s.allowRead(w, q)
		return
	}
	if acts && s.sink == nil {
		say(http.StatusForbidden, "This Board is read-only.")
		return
	}
	if !live {
		say(http.StatusNotFound, "No architecture review is open.")
		return
	}
	if q.URL.Query().Get("key") != reviewKey(address) {
		say(http.StatusConflict, "Another architecture review is open now. Look at it first.")
		return
	}
	base, token, _ := strings.Cut(address, "/?token=")
	request, err := http.NewRequestWithContext(q.Context(), q.Method, base+path, bytes.NewReader(body))
	if err != nil {
		say(http.StatusBadGateway, "The review could not be asked.")
		return
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if acts {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Marshal-Board-Origin", origin)
	}
	response, err := reviewDoorClient.Do(request)
	if err != nil {
		say(http.StatusBadGateway, "The review did not answer.")
		return
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, reviewRulesLimit+1))
	if err == nil && len(raw) > reviewRulesLimit {
		err = errors.New("too large")
	}
	if err != nil || response.StatusCode == http.StatusForbidden || response.StatusCode >= 300 && response.StatusCode < 400 {
		say(http.StatusBadGateway, "The review did not answer.")
		return
	}
	if !s.allowRead(w, q) {
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(response.StatusCode)
	_, _ = w.Write(raw)
}
