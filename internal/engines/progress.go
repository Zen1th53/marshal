package engines

import (
	"sync"
	"time"
)

// calmly is the shortest time between two lines, so that each can be read.
const calmly = 2 * time.Second

// pace hands lines on, but not too fast: of those that come too early only the
// newest is told, when its time has come. The line atOnce does not wait, and none waits
// for it: that the engine starts is over in a moment, or it is what goes on now.
type pace struct {
	say    func(string)
	atOnce string // "" is none

	mu    sync.Mutex
	last  time.Time
	next  string      // waits for its time
	timer *time.Timer // set while next waits
	over  bool
}

func (p *pace) line(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over {
		return
	}
	p.next = text
	if text == p.atOnce && text != "" {
		if p.timer != nil {
			p.timer.Stop()
			p.timer = nil
		}
		p.say(text)
		p.last = time.Time{}
		return
	}
	if p.timer != nil {
		return
	}
	if wait := calmly - time.Since(p.last); !p.last.IsZero() && wait > 0 {
		p.timer = time.AfterFunc(wait, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.timer == nil { // another line has come before it
				return
			}
			p.timer = nil
			p.tell()
		})
		return
	}
	p.tell()
}

func (p *pace) tell() {
	if !p.over {
		p.last = time.Now()
		p.say(p.next)
	}
}

// end drops a line that still waits. Nothing is said after it.
func (p *pace) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.over = true
	if p.timer != nil {
		p.timer.Stop()
	}
}
