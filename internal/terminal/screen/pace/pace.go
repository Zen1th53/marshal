package pace

import "time"

const (
	within = 160 * time.Millisecond // the longest that a letter waits
	burst  = 50 * time.Millisecond  // what comes in this time counts as one block
	small  = 40                     // letters of a block that is shown at once
)

// Pace is the writing out of one text. Every letter has a time at which it is shown at the
// latest, and all are shown as evenly as these times allow.
type Pace struct {
	shown float64
	total int       // letters that had come at the last look
	at    time.Time // of that look
	due   []mark    // in their order; empty while nothing waits
	since time.Time // when the present block began
	came  int       // letters of it
}

// mark says that the letters before end are shown at by.
type mark struct {
	end int
	by  time.Time
}

// From begins with a text of which so many letters are shown already.
func From(shown int) *Pace { return &Pace{shown: float64(shown), total: shown} }

// Shown is how many of the letters that have come are shown now.
func (p *Pace) Shown(now time.Time, total int) int {
	p.goOn(now)
	if came := total - p.total; came > 0 {
		if now.Sub(p.since) > burst {
			p.since, p.came = now, 0
		}
		p.came += came
		switch last := len(p.due) - 1; {
		case p.came > small:
			p.due = append(p.due, mark{total, now.Add(within)})
		case last >= 0: // a small piece does not make the wait longer
			p.due[last].end = total
		default:
			p.shown = float64(total)
		}
	} else if came < 0 { // marks around words were closed and are not shown any more
		p.shown = min(p.shown, float64(total))
		for i := range p.due {
			p.due[i].end = min(p.due[i].end, total)
		}
	}
	p.total = total
	return int(p.shown)
}

// goOn shows what the time since the last look allows.
func (p *Pace) goOn(now time.Time) {
	speed := 0.0
	for _, m := range p.due {
		if left := m.by.Sub(p.at); left > 0 {
			speed = max(speed, (float64(m.end)-p.shown)/float64(left))
		}
	}
	if len(p.due) > 0 {
		p.shown = min(p.shown+speed*float64(now.Sub(p.at)), float64(p.total))
	}
	for len(p.due) > 0 && (!now.Before(p.due[0].by) || p.shown >= float64(p.due[0].end)) {
		p.shown = max(p.shown, float64(p.due[0].end))
		p.due = p.due[1:]
	}
	p.at = now
}
