package tui

import (
	"encoding/base64"
	"sync"

	"github.com/Zen1th53/marshal/internal/app"
)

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
		return link + "#architecture/r=" + base64.RawURLEncoding.EncodeToString([]byte(reviewURL)), nil
	}
	return link + "#architecture", nil
}

// webArchitectureReview reads the live review without creating a Marshal
// session. A pending review takes precedence over the accepted map.
func (w *Workspace) webArchitectureReview() (string, bool, bool) {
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
}

// architectureCardLink reuses the card's one-use link across repaints. The
// owner's open and copy actions always take a fresh link and clear this cache.
func (w *Workspace) architectureCardLink(g ownerGate) string {
	if w.architectureGateLink(g) == "" {
		return ""
	}
	s := w.webBoard()
	s.mu.Lock()
	server := s.runningLocalServer()
	s.mu.Unlock()
	if server == nil {
		return ""
	}
	cache := &w.archCardLink
	cache.mu.Lock()
	defer cache.mu.Unlock()
	addr := server.Addr()
	if cache.link != "" && cache.gateKey == g.key && cache.digest == g.contractDigest && cache.addr == addr {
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
