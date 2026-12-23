package tui

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// hostWatchActor names the host watcher. It is never the owner. The thermal
// guard no longer asks anything of the owner, so a request that still names
// it (one queued by an earlier release) is refused as expired.
const hostWatchActor = "host-watch"

// errHostWatchExpired answers a host-watch request from an earlier release.
var errHostWatchExpired = errors.New("host-watch request expired")

// laneCapSink is where the thermal guard reads the cap and writes its
// Activity lines. The workspace implements it; tests use a fake.
type laneCapSink interface {
	// Dispatching names the effective global worker cap of the dispatching
	// run, or says why there is nothing to lower.
	Dispatching() (effective int, why string)
	// Activity writes one line to the Activity feed.
	Activity(msg string)
}

// hostGuardView is the guard as the Host view and the Web Board show it.
type hostGuardView struct {
	Active    bool
	Cap       int // effective cap of the dispatching run when the guard last looked; 0 unknown
	Lowered   int // workers Marshal starts at most while active; 0 none
	Temporary int // same number, kept for the vitals row; 0 none
}

// hostLaneGuard shows the machine guard on one screen: the lowered number of
// workers, the Activity lines and the HOST LOG words. The rule and the cap
// new starts use belong to the runtime (app.HotWorkerCap and
// app.PollingService.HostLaneCap), so closing this screen lifts nothing.
// effectiveCap limits starts only in a workspace that samples the host itself.
type hostLaneGuard struct {
	sink laneCapSink

	mu        sync.Mutex
	active    bool
	cap       int
	applied   int  // workers started at most; 0 until a start was really lowered
	announced bool // the "machine hot" line is written
	pending   bool // a start was lowered; the line is not written yet
}

func (g *hostLaneGuard) view() hostGuardView {
	g.mu.Lock()
	defer g.mu.Unlock()
	return hostGuardView{Active: g.active, Cap: g.cap, Lowered: g.applied, Temporary: g.applied}
}

// effectiveCap is the worker cap new starts use: the configured cap, or half
// of it while the machine is hot. It reads and records only; the watcher
// writes the Activity line (flush), so no workspace lock is taken on the
// admission path.
func (g *hostLaneGuard) effectiveCap(configured int) int {
	if g == nil {
		return configured
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return configured
	}
	to := app.HotWorkerCap(configured)
	if to <= 0 || to >= configured {
		return configured
	}
	g.applied = to
	if !g.announced {
		g.pending = true
	}
	return to
}

func hotLine(n int) string {
	return fmt.Sprintf("machine hot · starting at most %d workers until it cools", n)
}

const coolLine = "machine cooled · starting workers at the usual number again"

// flush follows a run that began on an already hot machine and writes its
// "machine hot" line once. It runs on the watcher's goroutine.
func (g *hostLaneGuard) flush() {
	if g == nil {
		return
	}
	g.mu.Lock()
	ask := g.active && g.applied == 0
	g.mu.Unlock()
	if ask {
		if cur, why := g.sink.Dispatching(); why == "" {
			g.effectiveCap(cur)
			g.mu.Lock()
			g.cap = cur
			g.mu.Unlock()
		}
	}
	g.mu.Lock()
	if !g.active || !g.pending {
		g.mu.Unlock()
		return
	}
	g.pending, g.announced = false, true
	n := g.applied
	g.mu.Unlock()
	g.sink.Activity(hotLine(n))
}

// trigger runs on the thermal rule's rising edge and says what it did.
func (g *hostLaneGuard) trigger(_ float64) string {
	g.mu.Lock()
	g.active, g.applied, g.announced, g.pending = true, 0, false, false
	cur, why := g.sink.Dispatching()
	if why != "" {
		g.mu.Unlock()
		return why + "; nothing lowered now"
	}
	g.cap = cur
	to := app.HotWorkerCap(cur)
	if to >= cur {
		g.mu.Unlock()
		return fmt.Sprintf("worker limit already %d; nothing to lower", cur)
	}
	g.applied, g.announced = to, true
	g.mu.Unlock()
	g.sink.Activity(hotLine(to))
	return fmt.Sprintf("starting at most %d workers until it cools", to)
}

// release runs on the thermal rule's falling edge and says what it did.
func (g *hostLaneGuard) release() string {
	g.mu.Lock()
	if !g.active {
		g.mu.Unlock()
		return ""
	}
	lifted := g.announced || g.pending
	g.clearLocked()
	g.mu.Unlock()
	if !lifted {
		return "nothing was lowered"
	}
	g.sink.Activity(coolLine)
	return "worker limit lifted"
}

// stop clears the guard when the watcher exits. A cap never outlives it.
func (g *hostLaneGuard) stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clearLocked()
}

func (g *hostLaneGuard) clearLocked() {
	g.active, g.applied, g.announced, g.pending = false, 0, false, false
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return s
}

// hostCapObject names the thermal lane cap request an earlier release put in
// the inbox; the inbox still labels one it finds.
const hostCapObject = "/host thermal-cap"

// workspaceLaneCapSink reads the dispatching run and writes Activity lines.
type workspaceLaneCapSink struct{ w *Workspace }

func (s workspaceLaneCapSink) Dispatching() (int, string) {
	p := s.w.marshalPanel()
	if p == nil {
		return 0, "no Marshal run is dispatching"
	}
	// The run snapshot's state is the one the Board shows.
	state := p.run.State
	if state == "" {
		state = p.State
	}
	if state != marshal.Dispatching {
		return 0, "no Marshal run is dispatching"
	}
	if p.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return 0, "in Manual the machine guard only warns"
	}
	// Both editions start workers under a global cap, so both are lowered.
	_, n := marshal.EffectiveWorkerLimits(p.run.Settings)
	return n, ""
}

func (s workspaceLaneCapSink) Activity(msg string) { s.w.RecordActivity(msg) }

// thermalLaneCap is the global worker cap new starts use while the machine
// is hot: the runtime's, with or without a screen. A workspace that samples
// the host itself uses its own guard.
func (w *Workspace) thermalLaneCap(configured int) int {
	if w.polling.PublishesHost() {
		n := w.polling.HostLaneCap(configured)
		if h := w.hostWatch.Load(); h != nil && n < configured {
			// Reviews are lowered too, in any state of the run: the screen
			// notes each lowered start, not only those of a dispatching run.
			h.guard.effectiveCap(configured)
		}
		return n
	}
	if h := w.hostWatch.Load(); h != nil {
		return h.guard.effectiveCap(configured)
	}
	return configured
}
