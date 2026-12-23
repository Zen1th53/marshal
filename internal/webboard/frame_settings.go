package webboard

import (
	"reflect"
	"time"
)

var (
	// frameSettingsWait is how long a frame waits for a capability read
	// before it goes out with the previous one.
	frameSettingsWait = 75 * time.Millisecond
	// frameSettingsEvery is how long a frame reuses the last capability
	// read when the settings source has no revision.
	frameSettingsEvery = 2 * time.Second
	// frameSettingsMaxAge bounds that reuse when it has one: a capability
	// that changes with no new revision (only because time passed, such as
	// a provider's limit reset) still shows within this time.
	frameSettingsMaxAge = 5 * time.Second
)

type frameSettingsRead struct {
	// Store activity can change the source revision on every repaint.
	// Reuse the user snapshot independently until an action or timeout.
	consoleUntil time.Time
	consolePath  string
	console      *ConsoleSettings
	revision     uint64
	// source is the settings source's revision when the read started.
	source uint64
	// until is when the read is too old to reuse.
	until  time.Time
	config *SettingsConfig
	state  *SettingsState
	done   chan struct{}
	// late says that a frame went out before the read had ended.
	late bool
}

// settingsForFrame lets quota and run frames continue updating while a
// capability read waits on SQLite. Action admission still reads live authority.
func (s *Server) settingsForFrame() *SettingsState {
	return s.frameSettings(nil)
}

// Passive streams share a capability snapshot while neither the frame
// revision nor the settings source's revision (SettingsConfig.Revision)
// changed, at most frameSettingsMaxAge; without a source revision, for
// frameSettingsEvery. A Board action changes the frame revision and
// bypasses this cache. Tokens are always minted against the current state
// of the server.
func (s *Server) frameSettings(revision *uint64) *SettingsState {
	s.settingsReadMu.Lock()
	read := s.settingsRead
	if read == nil {
		s.settingsReadMu.Unlock()
		return nil
	}
	source, tracked := read.config.revision()
	if revision != nil && read.state != nil && read.revision == *revision && read.source == source && time.Now().Before(read.until) {
		state := read.state
		s.settingsReadMu.Unlock()
		return s.mintSettingsFrame(*state)
	}
	if read.done == nil {
		if revision == nil || *revision != read.revision {
			read.consoleUntil = time.Time{}
		}
		if revision != nil {
			read.revision, read.source = *revision, source
			read.until = time.Now().Add(frameSettingsEvery)
			if tracked {
				read.until = time.Now().Add(frameSettingsMaxAge)
			}
		}
		s.frameMu.Lock()
		if s.closed || s.ctx.Err() != nil {
			s.frameMu.Unlock()
			// Closing: no new store read starts.
			state := read.state
			s.settingsReadMu.Unlock()
			if state == nil {
				return nil
			}
			return s.mintSettingsFrame(*state)
		}
		read.done = make(chan struct{})
		// Only a frame build, which Close already counts, starts a read.
		s.startDetached()
		s.frameMu.Unlock()
		go func() {
			defer s.finishDetached()
			s.refreshFrameSettings(read)
		}()
	}
	done := read.done
	s.settingsReadMu.Unlock()
	timer := time.NewTimer(frameSettingsWait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-s.ctx.Done():
	}
	s.settingsReadMu.Lock()
	state := read.state
	read.late = read.late || read.done == done
	s.settingsReadMu.Unlock()
	if state == nil {
		return nil
	}
	return s.mintSettingsFrame(*state)
}

func (s *Server) refreshFrameSettings(read *frameSettingsRead) {
	var state *SettingsState
	missed := false // a frame with older settings is out
	defer func() {
		if missed {
			s.renewFrame()
		}
	}()
	defer func() {
		// A failing settings source must leave the previous snapshot usable.
		_ = recover()
		s.settingsReadMu.Lock()
		defer s.settingsReadMu.Unlock()
		accepted := state != nil && (state.Capabilities != nil || read.state == nil ||
			state.ProjectID != read.state.ProjectID || state.Fence != read.state.Fence)
		if accepted {
			missed = read.late && !reflect.DeepEqual(read.state, state)
			read.state = state
			if state.consolePath != "" && read.consoleUntil.Before(read.until) {
				read.until = read.consoleUntil
			}
		}
		if (!accepted || state.Capabilities == nil) && time.Now().Add(frameSettingsEvery).Before(read.until) {
			// An incomplete read is retried after frameSettingsEvery, as
			// without a source revision.
			read.until = time.Now().Add(frameSettingsEvery)
		}
		close(read.done)
		read.done, read.late = nil, false
	}()
	next := read.config.readState(s.ctx)
	if next.consolePath != "" {
		if read.consolePath != next.consolePath || !time.Now().Before(read.consoleUntil) {
			read.console = readConsoleSettings(next.consolePath)
			read.consolePath = next.consolePath
			read.consoleUntil = time.Now().Add(frameSettingsMaxAge)
		}
		next.attachConsole(read.console, s.sink != nil)
	}
	state = &next
}
