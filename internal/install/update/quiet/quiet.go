package quiet

import (
	"os"
	"strings"
	"sync"
	"time"
)

// switchName is the environment variable with which a user forbids Marshal to
// look for new versions by itself.
const switchName = "MARSHAL_NO_UPDATE_CHECK"

// lasts is how long an answer is good. A window that asks once a day gets a new
// one each time.
const lasts = 12 * time.Hour

// Release is a release that was found.
type Release struct{ Version, Page string }

// Looker remembers the answer for a while, so that several windows cost one
// question. The zero value is ready.
type Looker struct {
	mu    sync.Mutex
	known Release
	at    time.Time // when it was found, or zero
}

// Look returns the newest release, or false when nobody may ask or no answer
// came. What did not work is not remembered. wanted is the user's setting; nil
// means yes.
func (l *Looker) Look(now time.Time, wanted func() bool, ask func() (Release, error)) (Release, bool) {
	if off() || wanted != nil && !wanted() {
		return Release{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.at.IsZero() || now.Sub(l.at) >= lasts {
		found, err := ask()
		if err != nil {
			return Release{}, false
		}
		l.known, l.at = found, now
	}
	return l.known, true
}

func off() bool {
	set := strings.TrimSpace(os.Getenv(switchName))
	return set != "" && set != "0" && !strings.EqualFold(set, "false")
}
