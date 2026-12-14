package webboard

import "time"

const frameSettingsWait = 75 * time.Millisecond

type frameSettingsRead struct {
	revision uint64
	checked  time.Time
	config   *SettingsConfig
	state    *SettingsState
	done     chan struct{}
}

// settingsForFrame lets quota and run frames continue updating while a
// capability read waits on SQLite. Action admission still reads live authority.
func (s *Server) settingsForFrame() *SettingsState {
	return s.frameSettings(nil)
}

// Passive streams share a recent capability snapshot. A Board action
// changes the revision and bypasses this cache. Tokens are always minted
// against the current state of the server.
func (s *Server) frameSettings(revision *uint64) *SettingsState {
	s.settingsReadMu.Lock()
	read := s.settingsRead
	if read == nil {
		s.settingsReadMu.Unlock()
		return nil
	}
	if revision != nil && read.state != nil && read.revision == *revision && time.Since(read.checked) < 2*time.Second {
		state := read.state
		s.settingsReadMu.Unlock()
		return s.mintSettingsFrame(*state)
	}
	if read.done == nil {
		if revision != nil {
			read.revision, read.checked = *revision, time.Now()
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
	s.settingsReadMu.Unlock()
	if state == nil {
		return nil
	}
	return s.mintSettingsFrame(*state)
}

func (s *Server) refreshFrameSettings(read *frameSettingsRead) {
	var state *SettingsState
	defer func() {
		// A failing settings source must leave the previous snapshot usable.
		_ = recover()
		s.settingsReadMu.Lock()
		defer s.settingsReadMu.Unlock()
		if state != nil && (state.Capabilities != nil || read.state == nil ||
			state.ProjectID != read.state.ProjectID || state.Fence != read.state.Fence) {
			read.state = state
		}
		close(read.done)
		read.done = nil
	}()
	next := read.config.readState(s.ctx)
	state = &next
}
