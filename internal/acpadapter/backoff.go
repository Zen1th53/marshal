package acpadapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const (
	firstWait   = time.Minute
	longestWait = 15 * time.Minute
)

// miss is a request that failed. It is kept on the disk, so that a Marshal that
// was just started does not wait for the same network again.
type miss struct {
	At      time.Time `json:"at,omitzero"`
	Count   int       `json:"count,omitempty"`
	Why     string    `json:"why,omitempty"`
	Offline bool      `json:"offline,omitempty"` // nothing answered at all
}

// holds reports whether it is too early to ask again: a minute after the first
// failure, then twice as long each time.
func (f miss) holds(now time.Time) bool {
	wait := longestWait
	if f.Count < 5 {
		wait = min(wait, firstWait<<max(0, f.Count-1))
	}
	age := now.Sub(f.At)
	return f.Count > 0 && age >= 0 && age < wait
}

// again adds a failure. Several within one wait are one: they are the same
// network.
func (f miss) again(now time.Time, why string, offline bool) miss {
	if !f.holds(now) {
		if age := now.Sub(f.At); age < 0 || age > 2*longestWait {
			f.Count = 0 // long ago
		}
		f.At, f.Count = now.UTC(), f.Count+1
	}
	f.Why, f.Offline = why, offline
	return f
}

func (m *Manager) missPath() string { return filepath.Join(m.Dir, "registry-missed.json") }

// registryMiss is the last failure to ask the registry, if it failed.
func (m *Manager) registryMiss() (f miss) {
	if data, err := os.ReadFile(m.missPath()); err != nil || json.Unmarshal(data, &f) != nil {
		return miss{}
	}
	return f
}

func (m *Manager) registryMissed(why string, offline bool) {
	m.setOffline(why)
	if data, err := json.Marshal(m.registryMiss().again(m.now(), why, offline)); err == nil {
		_ = writeFile(m.missPath(), data) // without it the registry is only asked again sooner
	}
}

func (m *Manager) registryAnswered() {
	m.setOffline("")
	_ = os.Remove(m.missPath())
}
