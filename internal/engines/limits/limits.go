package limits

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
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
// are left out. ok is false when it is no such answer.
func Read(raw json.RawMessage) (all []Limit, ok bool) {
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
	if json.Unmarshal(raw, &in) != nil || in.Pools == nil {
		return nil, false
	}
	// The plan's own pool has a name of its own at both adapters. The order says nothing;
	// only where no pool has that name the first one is taken for it.
	plan := 0
	for i, pool := range in.Pools {
		if pool.ID == "codex" || pool.ID == "plan" {
			plan = i
		}
	}
	for i, pool := range in.Pools {
		for _, m := range pool.Meters {
			if m.Used == nil {
				continue
			}
			name := m.Label
			if name == "" {
				name = pool.Label
			}
			// The windows of the other pools have the same names as those of the plan, so
			// theirs comes before; the weekly pool of a model says it all by itself.
			of := ""
			if i != plan {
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
	return all, true
}

// span reads the lengths that are used here: PT5H, P7D.
func span(text string) time.Duration {
	for _, unit := range []struct {
		before, after string
		one           time.Duration
	}{{"PT", "H", time.Hour}, {"PT", "M", time.Minute}, {"P", "D", 24 * time.Hour}, {"P", "W", 7 * 24 * time.Hour}} {
		if number, ok := strings.CutPrefix(text, unit.before); ok {
			if number, ok = strings.CutSuffix(number, unit.after); ok {
				if n, err := strconv.Atoi(number); err == nil && n > 0 {
					return time.Duration(n) * unit.one
				}
			}
		}
	}
	return 0
}
