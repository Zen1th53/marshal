package marshal

import (
	"errors"
	"sync/atomic"
	"testing"
)

// AutoLockedText is what every surface answers when Auto is chosen while it
// is locked.
const AutoLockedText = "Auto is locked in this version and comes back soon. In Manual you order each step of the same work."

// ErrAutoLocked refuses to choose, start or continue Auto.
var ErrAutoLocked = errors.New(AutoLockedText)

// autoOpen opens Auto in a test process. No setting, flag or environment
// variable reaches it.
var autoOpen atomic.Bool

// AutoLocked reports whether Auto can be neither chosen nor started. Every
// surface and every writer asks this one function.
func AutoLocked() bool { return !autoOpen.Load() }

// SetAutoOpenForTests opens or locks Auto for a test process, so the tests of
// Auto keep running while the product has it locked. restore puts the earlier
// state back.
func SetAutoOpenForTests(open bool) (restore func()) {
	if !testing.Testing() {
		panic("Auto can be opened by tests only")
	}
	before := autoOpen.Swap(open)
	return func() { autoOpen.Store(before) }
}

// ProjectWorkMode is the work mode of a project whose settings say saved:
// Manual, whatever is saved, while Auto is locked. The mode a run recorded is
// history and is read with Settings.EffectiveWorkMode.
func ProjectWorkMode(saved WorkMode) WorkMode {
	if AutoLocked() {
		return WorkModeManual
	}
	return saved
}

// AutoRunLocked refuses to go on with a run that Auto started while Auto is
// locked.
func (r Run) AutoRunLocked() error {
	if AutoLocked() && r.Settings.EffectiveWorkMode() == WorkModeAuto {
		return ErrAutoLocked
	}
	return nil
}
