package shell

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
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
	data, err := json.Marshal(kept{Port: s.number, Keys: s.keys})
	s.mu.Unlock()
	if err == nil {
		_ = s.site.Door.Keep(data)
	}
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
