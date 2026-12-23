package acpadapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// maxFirstTurnCrashes is how often in a row a new version may fail inside its
// first turn.
const maxFirstTurnCrashes = 2

// state is what Marshal remembers about an adapter.
type state struct {
	// Current is the version in use: it answered and opened a session.
	Current string `json:"current,omitempty"`
	// LastGood is the version before it.
	LastGood string `json:"lastGood,omitempty"`
	// Trying answered but has not opened a session yet.
	Trying string `json:"trying,omitempty"`
	// Bad versions are not tried again.
	Bad []string `json:"bad,omitempty"`

	// Worked says that Current finished a turn; until then Crashes counts.
	Worked  bool `json:"worked,omitempty"`
	Crashes int  `json:"crashes,omitempty"`

	Runner      string    `json:"runner,omitempty"`
	InstalledAt time.Time `json:"installedAt,omitzero"`
}

func (s *state) reject(version string) {
	if !slices.Contains(s.Bad, version) {
		s.Bad = append(s.Bad, version)
	}
	if s.Trying == version {
		s.Trying = ""
	}
	if s.LastGood == version {
		s.LastGood = ""
	}
	if s.Current == version {
		s.Current, s.Worked, s.Crashes = s.LastGood, s.LastGood != "", 0
	}
}

// confirm takes the version that was being tried into use.
func (s *state) confirm(version string) {
	if s.Trying != version {
		return
	}
	s.Trying = ""
	if s.Current == version {
		return
	}
	if s.Current != "" && (s.Worked || s.LastGood == "") {
		s.LastGood = s.Current
	}
	s.Current, s.Worked, s.Crashes = version, false, 0
}

func (m *Manager) statePath(a Adapter) string { return filepath.Join(m.folder(a), "state.json") }

// load reads the state. One that is missing or cannot be read is an empty one:
// the versions on the disk are then asked again before they are used.
func (m *Manager) load(a Adapter) state {
	var s state
	data, err := os.ReadFile(m.statePath(a))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return state{}
	}
	for _, version := range []*string{&s.Current, &s.LastGood, &s.Trying} {
		if !plainVersion(*version) {
			*version = ""
		}
	}
	return s
}

// update changes the state under a lock of its own, which is held only for a
// moment: a report about a conversation never waits for a download.
func (m *Manager) update(a Adapter, change func(*state)) (state, error) {
	unlock, err := lockFile(filepath.Join(m.folder(a), ".state.lock"))
	if err != nil {
		return state{}, err
	}
	defer unlock()
	s := m.load(a)
	change(&s)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return s, err
	}
	return s, writeFile(m.statePath(a), append(data, '\n'))
}

// writeFile replaces path through a temporary file in the same folder, so a
// reader never sees half a file.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closed := tmp.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
