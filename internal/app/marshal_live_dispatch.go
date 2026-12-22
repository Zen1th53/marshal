package app

import (
	"sync"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// marshalLiveDispatches records the Marshal workers this process launched and
// has not yet collected. A MarshalService is rebuilt per command, so the
// registry lives on the Runtime (or, for a service without one, in a package
// fallback). Resume uses it to tell a worker that is still running in
// parallel apart from one a restart really interrupted.
var marshalLiveFallback sync.Map

func (s *MarshalService) liveDispatches() *sync.Map {
	if s != nil && s.runtime != nil {
		return &s.runtime.marshalLive
	}
	return &marshalLiveFallback
}

func (s *MarshalService) marshalLiveKey(runID, taskID string) string {
	return s.Repository + "\x00" + s.ProjectID + "\x00" + runID + "\x00" + taskID
}

func (s *MarshalService) markDispatchLive(runID string, launched []MarshalDispatch) {
	for _, d := range launched {
		s.liveDispatches().Store(s.marshalLiveKey(runID, d.TaskID), d)
	}
}

func (s *MarshalService) clearDispatchLive(runID, taskID string) {
	s.liveDispatches().Delete(s.marshalLiveKey(runID, taskID))
}

func (s *MarshalService) dispatchLive(runID, taskID string) bool {
	_, ok := s.liveDispatches().Load(s.marshalLiveKey(runID, taskID))
	return ok
}

// collectingLaunch reports whether this process launched the worker of slot and
// has not yet collected its result.
func (s *MarshalService) collectingLaunch(runID string, slot marshal.WorkerSlot) bool {
	live, ok := s.liveDispatches().Load(s.marshalLiveKey(runID, slot.TaskID))
	if !ok {
		return false
	}
	d, ok := live.(MarshalDispatch)
	if !ok || d.Handle == nil {
		return false
	}
	receipt, ok := d.Handle.LaunchReceipt()
	return ok && receipt.Key == slot.LaunchKey
}
