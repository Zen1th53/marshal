package engines

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/limits"
)

// Limit is how much of one window of an account's allowance is used.
type Limit struct {
	Engine, Title string        // as in Engine
	Name          string        // the window in the engine's words, such as "5h limit"
	Used          float64       // percent
	Window        time.Duration // 0 is not known
	Resets        time.Time     // zero is not known
}

// limitsWait is how long one engine may take to tell its limits.
const limitsWait = 8 * time.Second

// Limits asks the engines that have an open session for the limits of the account
// that it uses. It starts nothing: an engine without an open session, and one that
// does not tell its limits, is not in the list.
func (h *Head) Limits(ctx context.Context) (all []Limit) {
	ctx, cancel := context.WithTimeout(ctx, limitsWait)
	defer cancel()
	open := map[string]*open{}
	h.mu.Lock()
	for _, one := range h.sessions {
		if one.talk.Alive() {
			open[one.engine] = one
		}
	}
	h.mu.Unlock()
	for _, e := range h.Engines() {
		one := open[e.Name]
		if one == nil {
			continue
		}
		raw, err := one.talk.Quota(ctx)
		if err != nil {
			continue
		}
		found, _ := limits.Read(raw)
		for _, l := range found {
			all = append(all, Limit{Engine: e.Name, Title: e.Title, Name: l.Name, Used: l.Used, Window: l.Window, Resets: l.Resets})
		}
	}
	return all
}
