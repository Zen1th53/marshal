package app

import (
	"fmt"
	"sync"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// OwnerWait is what a running execution waits for from the owner while it
// holds the run: nothing builds, reviews or merges until the owner acts.
// The zero value means the execution is not waiting for the owner.
type OwnerWait struct {
	// Kind is "architecture" while delivery waits for the owner's Accept.
	Kind string
	// Revision is the architecture revision that waits for the Accept.
	Revision int64
}

// Waiting reports whether the execution waits for the owner.
func (w OwnerWait) Waiting() bool { return w.Kind != "" }

// Line is the wait in plain words with the key that acts on it.
func (w OwnerWait) Line() string {
	switch w.Kind {
	case "architecture":
		if w.Revision > 0 {
			return fmt.Sprintf("Waiting for you to Accept the architecture (revision %d): press a on the Board to open Architecture, then select Accept in the Web Board.", w.Revision)
		}
		return "Waiting for you to Accept the architecture: press a on the Board to open Architecture, then select Accept in the Web Board."
	}
	return ""
}

// marshalOwnerWaits records, per run, the owner decision an execution of
// this process waits for. A MarshalService is rebuilt per command, so the
// registry is shared like the live-dispatch registry.
var marshalOwnerWaits sync.Map

func (s *MarshalService) ownerWaitKey(runID string) string {
	return s.Repository + "\x00" + s.ProjectID + "\x00" + runID
}

func (s *MarshalService) setOwnerWait(runID string, w OwnerWait) {
	if !w.Waiting() {
		marshalOwnerWaits.Delete(s.ownerWaitKey(runID))
		return
	}
	marshalOwnerWaits.Store(s.ownerWaitKey(runID), w)
}

// OwnerWait is the owner decision the running execution of runID waits for,
// or the zero value when it is working or not running.
func (s *MarshalService) OwnerWait(runID string) OwnerWait {
	if s == nil || s.ActiveExecution(runID) == "" {
		return OwnerWait{}
	}
	v, ok := marshalOwnerWaits.Load(s.ownerWaitKey(runID))
	if !ok {
		return OwnerWait{}
	}
	return v.(OwnerWait)
}

// noteArchitectureContinuing writes the Activity line for an owner Accept
// that lets a waiting run go on, on the Board and the Web Activity alike.
func (s *MarshalService) noteArchitectureContinuing() {
	if s != nil && s.RecordActivity != nil {
		s.RecordActivity(marshal.ArchitectureContinuing)
	}
}
