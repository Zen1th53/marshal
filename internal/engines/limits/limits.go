package limits

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/limits/antigravity"
)

// Limit is one window of an account's allowance.
type Limit struct {
	Pool   string        // whose window it is, such as the name of a model; empty for the plan's own
	Name   string        // in the engine's words, such as "5h limit"; it names the pool too
	Used   float64       // percent
	Window time.Duration // 0 is not known
	Resets time.Time     // zero is not known
}

// Whole reports whether a pool, by the engine's own code, is for everything that the
// account does, and not for one model. An engine that names none means the account.
func Whole(pool string) bool {
	return slices.Contains([]string{"", "codex", "plan", "credits", "extra_usage"}, pool)
}

// Read reads the answer to quota/status. Windows whose use the engine does not tell
// are left out.
func Read(raw json.RawMessage) (all []Limit) {
	var in struct {
		Pools []struct {
			ID     string `json:"poolId"`
			Label  string `json:"label"`
			Meters []struct {
				Label  string   `json:"label"`
				Used   *float64 `json:"usedPercent"`
				Window string   `json:"window"`
				Resets string   `json:"resetsAt"`
			} `json:"meters"`
		} `json:"pools"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	// A model can be the only pool in the reply.
	for _, pool := range in.Pools {
		for _, m := range pool.Meters {
			if m.Used == nil || *m.Used < 0 || *m.Used > 100 {
				continue
			}
			name := m.Label
			if name == "" {
				name = pool.Label
			}
			// The windows of the other pools have the same names as those of the plan, so
			// theirs comes before; the weekly pool of a model says it all by itself.
			of := ""
			if pool.ID != "codex" && pool.ID != "plan" && pool.ID != "" {
				if of = pool.Label; of == "" {
					of = "Another limit"
				}
				if strings.HasPrefix(pool.ID, "seven_day_") {
					name, of = of, strings.TrimSuffix(of, " weekly") // the name of the model
				} else if of != name {
					name = of + ": " + name
				}
			}
			resets, _ := time.Parse(time.RFC3339, m.Resets)
			all = append(all, Limit{Pool: of, Name: name, Used: *m.Used, Window: span(m.Window), Resets: resets})
		}
	}
	return all
}

// span reads the lengths that are used here: PT5H, P7D.
func span(text string) time.Duration {
	for _, unit := range []struct {
		before, after string
		one           time.Duration
	}{{"PT", "H", time.Hour}, {"PT", "M", time.Minute}, {"P", "D", 24 * time.Hour}, {"P", "W", 7 * 24 * time.Hour}} {
		if number, ok := strings.CutPrefix(text, unit.before); ok {
			if number, ok = strings.CutSuffix(number, unit.after); ok {
				if n, err := strconv.Atoi(number); err == nil && n > 0 && int64(n) <= int64((1<<63-1)/unit.one) {
					return time.Duration(n) * unit.one
				}
			}
		}
	}
	return 0
}

// FreshFor bounds the age of a saved Antigravity report.
const FreshFor = antigravity.FreshFor

// SavedAntigravity gives the windows as percentages used, like quota/status.
func SavedAntigravity(now time.Time) ([]Limit, time.Time, bool) {
	windows, at, broken := antigravity.Saved(now)
	var all []Limit
	for _, w := range windows {
		all = append(all, Limit{Pool: w.Group, Name: w.Name, Used: w.Used, Window: w.Span, Resets: w.Reset})
	}
	return all, at, broken
}
