package webboard

import "time"

const frameSettingsWait = 75 * time.Millisecond

type frameSettingsRead struct {
	config *SettingsConfig
	state  *SettingsState
	done   chan struct{}
}

// settingsForFrame lets quota and run frames continue updating while a
// capability read waits on SQLite. Action admission still reads live authority.
func (s *Server) settingsForFrame() *SettingsState {
	s.settingsReadMu.Lock()
	read := s.settingsRead
	if read == nil {
		s.settingsReadMu.Unlock()
		return nil
	}
	if read.done == nil {
		read.done = make(chan struct{})
		go s.refreshFrameSettings(read)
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
		if state != nil {
			read.state = state
		}
		close(read.done)
		read.done = nil
	}()
	next := read.config.Source()
	state = &next
}
