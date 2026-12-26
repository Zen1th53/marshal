package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/web/shell/fresh"
)

// Door is what lets a browser that had the page open it again after Marshal was
// started anew. What is kept holds no secret: the browsers' keys are kept as
// their hashes. Both may be nil: then a browser is known until Marshal ends.
type Door struct {
	// Kept gives back what Keep was given last; nothing when there is none.
	Kept func() ([]byte, error)
	Keep func([]byte) error
}

const maxKeys = 64

// kept is the form in which it is kept.
type kept struct {
	Port int      `json:"port"`
	Keys []string `json:"keys"`
	Ask  *asking  `json:"ask,omitempty"`
}

// asking is a key for one question of another Marshal. Only who may write where the
// door is kept can put it there.
type asking struct {
	Key   string    `json:"key"` // its hash
	Until time.Time `json:"until"`
}

// LinkOfRunning asks the Marshal whose door this is, and which runs already, for a
// fresh link to its page.
func LinkOfRunning(ctx context.Context, d Door) (string, error) {
	now := d.read()
	if now.Port <= 0 || now.Port >= 1<<16 || d.Keep == nil {
		return "", errors.New("the Marshal that runs already has no Web page")
	}
	key, err := randomToken()
	if err != nil {
		return "", err
	}
	now.Ask = &asking{Key: hashed(key), Until: time.Now().Add(time.Minute)}
	if err := d.keep(now); err != nil {
		return "", err
	}
	defer func() {
		if now := d.read(); now.Ask != nil { // that Marshal may have kept something since
			now.Ask = nil
			_ = d.keep(now)
		}
	}()
	return fresh.Ask(ctx, now.Port, key)
}

// asks reports whether key is that of another Marshal which asks now.
func (d Door) asks(key string) bool {
	a := d.read().Ask
	return key != "" && a != nil && equalSecret(a.Key, hashed(key)) && time.Now().Before(a.Until)
}

func (d Door) keep(k kept) error {
	data, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return d.Keep(data)
}

func (d Door) read() kept {
	var k kept
	if d.Kept != nil {
		if data, err := d.Kept(); err == nil {
			_ = json.Unmarshal(data, &k)
		}
	}
	return k
}

// remember keeps the port and the keys. A browser that is forgotten opens the
// page with a new link, so a failure stops nothing.
func (s *Server) remember() {
	if s.site.Door.Keep == nil {
		return
	}
	s.keeping.Lock()
	defer s.keeping.Unlock()
	s.mu.Lock()
	now := kept{Port: s.number, Keys: slices.Clone(s.keys)}
	s.mu.Unlock()
	_ = s.site.Door.keep(now)
}

func hashed(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// known reports whether a browser has a good key. It needs mu.
func (s *Server) known(key string) bool { return key != "" && slices.Contains(s.keys, hashed(key)) }

// admit adds the key of a browser. It needs mu.
func (s *Server) admit(key string) {
	s.keys = append(s.keys, hashed(key))
	if len(s.keys) > maxKeys {
		s.keys = slices.Delete(s.keys, 0, len(s.keys)-maxKeys)
	}
}
