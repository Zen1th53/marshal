package quiet

import (
	"os"
	"strings"
	"sync"
)

// switchName is the environment variable with which a user forbids Marshal to
// look for new versions by itself.
const switchName = "MARSHAL_NO_UPDATE_CHECK"

// Release is a release that was found.
type Release struct{ Version, Page string }

// Looker asks once and remembers the answer, so that several windows cost one
// question. The zero value is ready.
type Looker struct {
	mu    sync.Mutex
	known *Release
}

// Look returns the newest release, or false when nobody may ask or no answer
// came. What did not work is not remembered. wanted is the user's setting; nil
// means yes.
func (l *Looker) Look(wanted func() bool, ask func() (Release, error)) (Release, bool) {
	if off() || wanted != nil && !wanted() {
		return Release{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.known == nil {
		found, err := ask()
		if err != nil {
			return Release{}, false
		}
		l.known = &found
	}
	return *l.known, true
}

func off() bool {
	set := strings.TrimSpace(os.Getenv(switchName))
	return set != "" && set != "0" && !strings.EqualFold(set, "false")
}
