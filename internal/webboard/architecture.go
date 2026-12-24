package webboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

type ArchitectureSource func(context.Context) (architectureworkspace.Snapshot, error)
type ArchitectureHistorySource func(context.Context, string, int64) (architectureworkspace.Snapshot, error)
type architectureSource struct {
	read    ArchitectureSource
	history ArchitectureHistorySource
}

func (s *Server) ConfigureArchitecture(source ArchitectureSource, history ...ArchitectureHistorySource) {
	var h ArchitectureHistorySource
	if len(history) > 0 {
		h = history[0]
	}
	s.architecture.Store(&architectureSource{source, h})
}
func (s *Server) serveArchitecture(w http.ResponseWriter, q *http.Request) {
	if origin := q.Header.Get("Origin"); origin != "" && !s.originAllowed(origin) {
		deny(w, http.StatusForbidden, "Open the Board from its own origin.")
		return
	}
	source := s.architecture.Load()
	if source == nil || source.read == nil {
		deny(w, http.StatusServiceUnavailable, "Architecture is unavailable for this Board.")
		return
	}
	var snapshot architectureworkspace.Snapshot
	var err error
	kind := q.URL.Query().Get("kind")
	if kind != "" {
		revision, parseErr := strconv.ParseInt(q.URL.Query().Get("revision"), 10, 64)
		if parseErr != nil || revision < 1 || (kind != "NOW" && kind != "THEN") || source.history == nil {
			deny(w, 400, "Invalid revision.")
			return
		}
		snapshot, err = source.history(q.Context(), kind, revision)
	} else {
		snapshot, err = source.read(q.Context())
	}
	if !s.allowRead(w, q) {
		return
	}
	if kind == "" && errors.Is(err, projectcontext.ErrReviewPending) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		deny(w, http.StatusServiceUnavailable, "The architecture could not be read.")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(snapshot)
}

type architecturePointer = atomic.Pointer[architectureSource]

// ReviewInfo is the review the Architecture section embeds, as the frame
// carries it: never its address or key.
type ReviewInfo struct {
	Key      string `json:"key"`
	ReadOnly bool   `json:"readOnly"`
}

// ArchitectureReviewSource reports the live review's private address and
// whether it is read-only; ok is false when none is live. It is called on
// every frame build: it must only read memory.
type ArchitectureReviewSource func() (url string, readOnly, ok bool)

type architectureReviewAccess struct {
	source ArchitectureReviewSource
	revoke func()
}

// ConfigureArchitectureReview sets where the live review is read from and
// how to revoke it when the Board rotates its bearer.
func (s *Server) ConfigureArchitectureReview(source ArchitectureReviewSource, revoke func()) {
	s.review.Store(&architectureReviewAccess{source, revoke})
	s.invalidateFrame()
}

var reviewAddress = regexp.MustCompile(`^http://127\.0\.0\.1:([0-9]{2,5})/\?token=[0-9a-f]{64}$`)

// reviewKey names a review address in the frame without revealing it.
func reviewKey(url string) string {
	sum := sha256.Sum256([]byte("marshal-review\x00" + url))
	return hex.EncodeToString(sum[:])[:16]
}

// liveReview is the live review's address, when one is live and its address
// has the exact shape the page may frame.
func (s *Server) liveReview() (url string, readOnly, ok bool) {
	access := s.review.Load()
	if access == nil || access.source == nil {
		return "", false, false
	}
	url, readOnly, ok = access.source()
	portMatch := reviewAddress.FindStringSubmatch(url)
	if !ok || portMatch == nil {
		return "", false, false
	}
	port, err := strconv.Atoi(portMatch[1])
	if err != nil || port < 1 || port > 65535 {
		return "", false, false
	}
	return url, readOnly, true
}

func (s *Server) reviewForFrame() *ReviewInfo {
	url, readOnly, ok := s.liveReview()
	if !ok {
		return nil
	}
	return &ReviewInfo{Key: reviewKey(url), ReadOnly: readOnly}
}

// serveArchitectureReview is GET /api/architecture/review, after the bearer
// check: the address of the live review, for the page to frame.
func (s *Server) serveArchitectureReview(w http.ResponseWriter, q *http.Request) {
	if origin := q.Header.Get("Origin"); origin != "" && !s.originAllowed(origin) {
		deny(w, http.StatusForbidden, "Open the Board from its own origin.")
		return
	}
	if sites := q.Header.Values("Sec-Fetch-Site"); len(sites) != 0 && (len(sites) != 1 || sites[0] != "same-origin") {
		deny(w, http.StatusForbidden, "Open the Board from its own origin.")
		return
	}
	url, readOnly, ok := s.liveReview()
	if !ok {
		deny(w, http.StatusNotFound, "No architecture review is open.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	state, rules := s.readReview(q.Context(), url)
	writeJSON(w, http.StatusOK, struct {
		Key      string       `json:"key"`
		ReadOnly bool         `json:"readOnly"`
		URL      string       `json:"url"`
		Rules    []ReviewRule `json:"rules,omitempty"`
		// State is what the review page itself draws: the proposal, its layouts
		// and its changes. The map in the Board draws the same.
		State json.RawMessage `json:"state,omitempty"`
	}{reviewKey(url), readOnly, url, rules, state})
}

// ReviewRule is one rule of the architecture a review shows, as the Accept
// screen lists it. Status is projectcontext.RuleConfirmed for a rule that
// restates a memory record the owner confirmed and binds through it,
// projectcontext.RuleBinding for a rule of the architecture itself that
// restates no confirmed record, or projectcontext.RuleSuggested for one that
// restates a memory record the owner has not confirmed and does not bind.
type ReviewRule struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

// reviewRulesLimit bounds the review state the Board reads for its rules.
const reviewRulesLimit = 16 << 20

// reviewRulesClient reads the live review on this machine only: no proxy, no
// redirect, a short wait.
var reviewRulesClient = &http.Client{
	Timeout:       2 * time.Second,
	Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// readReview reads the live review at address: its state as the review page gets
// it, and the rules of the architecture it shows, each marked confirmed, binding
// or suggested, so the list is exactly what the owner accepts there. Both are nil
// when the review cannot be read: the review page still shows them.
func (s *Server) readReview(ctx context.Context, address string) (json.RawMessage, []ReviewRule) {
	if !reviewAddress.MatchString(address) {
		return nil, nil
	}
	origin, token, _ := strings.Cut(address, "/?token=")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/review", nil)
	if err != nil {
		return nil, nil
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := reviewRulesClient.Do(request)
	if err != nil {
		return nil, nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, nil
	}
	var state struct {
		Architecture struct {
			Constraints []string `json:"constraints"`
			// projectcontext.ConfirmedRulesKey.
			Confirmed []string `json:"confirmed_constraints"`
		} `json:"architecture"`
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, reviewRulesLimit))
	if err != nil || json.Unmarshal(raw, &state) != nil {
		return nil, nil
	}
	return raw, ReviewRules(state.Architecture.Constraints, state.Architecture.Confirmed...)
}

// ReviewRules marks each rule a review lists as confirmed, binding or
// suggested. confirmed are the rules the review itself names as confirmed
// (projectcontext.ConfirmedRulesKey); with none given, no rule is confirmed.
func ReviewRules(constraints []string, confirmed ...string) []ReviewRule {
	rules := make([]ReviewRule, 0, len(constraints))
	for _, shown := range constraints {
		text, status := projectcontext.RuleStatus(shown, confirmed...)
		if strings.TrimSpace(text) == "" {
			continue
		}
		rules = append(rules, ReviewRule{Text: text, Status: status})
	}
	return rules
}
