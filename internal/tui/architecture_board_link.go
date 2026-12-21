package tui

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app"
)

const architectureHandoffFragment = "#architecture/r="

// architectureBoardTarget opens the Architecture section on a fresh one-use
// Board link. reviewURL is supplied for reviews owned by this workspace.
func (w *Workspace) architectureBoardTarget(reviewURL string) (string, error) {
	w.archCardLink.mu.Lock()
	w.archCardLink.link = ""
	w.archCardLink.mu.Unlock()
	link, err := w.webBoardLink()
	if err != nil {
		return "", err
	}
	if w.webBoardIsRemote() && reviewURL != "" {
		// The host's Board cannot see a review this process owns.
		return link + architectureHandoffFragment + base64.RawURLEncoding.EncodeToString([]byte(reviewURL)), nil
	}
	return link + "#architecture", nil
}

// An opener may include its arguments in an error. The hosted handoff is
// only for the browser.
func openArchitectureBoardTarget(ctx context.Context, open func(context.Context, string) error, target string) error {
	if remoteBoardSession() {
		return errBrowserKeptClosed
	}
	err := open(ctx, target)
	if err != nil && strings.Contains(target, architectureHandoffFragment) {
		return errors.New("the browser could not open the hosted architecture review")
	}
	return err
}

func (w *Workspace) revokeBoardArchitectureReviews() {
	if s := w.liveArchitectureReview(ownerGate{}); s != nil {
		_ = s.Close()
	}
	w.closeWebTeamReview()
}

// webArchitectureReview reads the live review without creating a Marshal
// session. A pending review takes precedence over the accepted map.
func (w *Workspace) webArchitectureReview() (string, bool, bool) {
	w.gates.mu.Lock()
	pending := w.gates.contract
	w.gates.mu.Unlock()
	if editionExtreme && pending != nil && !w.manualModeSeen.Load() {
		if w.planApprovalBeforeArchitecture(w.marshalPanel()) {
			return "", false, false
		}
		g := ownerGate{contractDigest: pending.Digest}
		if s := w.liveArchitectureReview(g); s != nil {
			return s.URL, s.ReadOnly, true
		}
		return "", false, false
	}
	if s := w.liveArchitectureReview(ownerGate{}); s != nil {
		return s.URL, s.ReadOnly, true
	}
	w.webTeam.mu.Lock()
	s := w.webTeam.review
	w.webTeam.mu.Unlock()
	if architectureReviewLive(s) {
		return s.URL, true, true
	}
	return "", false, false
}

func architectureReviewLive(s *app.ArchitectureReviewSession) bool {
	if s == nil {
		return false
	}
	select {
	case <-s.Done:
		return false
	default:
		return true
	}
}

type architectureCardLinkState struct {
	mu                          sync.Mutex
	gateKey, digest, addr, link string
	// fetching is set while a link is taken in the background for a card
	// the paint path cannot block on (a Board hosted by serve, or a local
	// Board that is not running yet).
	fetching bool
}

// architectureCardLink reuses the card's one-use link across repaints. The
// owner's open and copy actions always take a fresh link and clear this cache.
func (w *Workspace) architectureCardLink(g ownerGate) string {
	noDisplay := g.kind == decisionArchitecture && w.architectureNoDisplay()
	if !g.autoReview && w.architectureGateLink(g) == "" && !noDisplay {
		return ""
	}
	s := w.webBoard()
	s.mu.Lock()
	server := s.runningLocalServer()
	s.mu.Unlock()
	if server == nil {
		if !g.autoReview && !noDisplay {
			return ""
		}
		// Start the Board or get its link from the host off the paint path.
		return w.architectureCardLinkLater(g)
	}
	cache := &w.archCardLink
	cache.mu.Lock()
	defer cache.mu.Unlock()
	addr := server.Addr()
	if cache.link != "" && cache.gateKey == g.key && cache.digest == g.contractDigest && cache.addr == addr &&
		(!g.autoReview || server.LinkUnspent(strings.TrimSuffix(cache.link, "#architecture"))) {
		return cache.link
	}
	link, err := server.Link()
	if err != nil {
		return ""
	}
	cache.gateKey, cache.digest, cache.addr = g.key, g.contractDigest, addr
	cache.link = link + "#architecture"
	return cache.link
}

// architectureCardLinkLater returns the card link taken for gate g, and when
// there is none starts taking one: from the hosting Board, or by starting the
// local Board. The card is painted again once the link is there.
func (w *Workspace) architectureCardLinkLater(g ownerGate) string {
	cache := &w.archCardLink
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.link != "" && cache.gateKey == g.key && cache.digest == g.contractDigest && cache.addr == "" {
		return cache.link
	}
	if cache.fetching {
		return ""
	}
	cache.fetching = true
	w.startBackground(w.workers.context(), func(context.Context) {
		link, addr := architectureCardLinkFetch(w)
		cache.mu.Lock()
		cache.fetching = false
		// The link is kept with the address of the Board that minted it, so
		// the next paint reuses it once that Board runs; a link a paint took
		// for this gate meanwhile stays the card's.
		if link != "" && (cache.link == "" || cache.gateKey != g.key || cache.digest != g.contractDigest || cache.addr != addr) {
			cache.gateKey, cache.digest, cache.addr = g.key, g.contractDigest, addr
			cache.link = link + "#architecture"
		}
		cache.mu.Unlock()
		if link != "" {
			w.requestRepaint()
		}
	})
	return ""
}

// architectureCardLinkFetch takes a fresh Board link for the card: from the
// hosting Board (address ""), or from the local Board, started if needed,
// with that Board's address. It is set in init because the Board's own
// paint path reaches the card link.
var architectureCardLinkFetch func(*Workspace) (link, addr string)

func init() {
	architectureCardLinkFetch = func(w *Workspace) (string, string) {
		if w.webBoardIsRemote() {
			link, _ := w.webBoardLink()
			return link, ""
		}
		server, err := w.webBoardServer()
		if err != nil || server == nil {
			return "", ""
		}
		link, err := server.Link()
		if err != nil {
			return "", ""
		}
		return link, server.Addr()
	}
}
