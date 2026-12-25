package project

import (
	"errors"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/project/figures"
)

// Figures are measured on this computer, for this project, and stay here: they are
// in no report and no copy. Nothing decides by them.

// FigureKind says what was measured.
type FigureKind string

const (
	FigureCheck   FigureKind = "check"   // how long a check of the project took
	FigureSilence FigureKind = "silence" // how long a worker told nothing, the longest time in one job
	FigureLimit   FigureKind = "limit"   // how long an engine could not work because of its limit
	FigureMemory  FigureKind = "memory"  // the most memory that was held at once
)

var figureKinds = []FigureKind{FigureCheck, FigureSilence, FigureLimit, FigureMemory}

// Figure sums up the last hundred measurements of one thing.
type Figure struct {
	Kind  FigureKind
	About string // what was measured: the check, or the engine
	Count int
	Last  time.Time // when it was measured last

	// Of memory in bytes, of everything else in time; the other two are zero.
	Usual, Longest time.Duration // as many took longer as shorter
	UsualMemory    uint64
	LargestMemory  uint64
}

// KeepTime keeps how long something took. about is shown to the user: the name of
// the check or the engine.
func (p *Project) KeepTime(kind FigureKind, about string, took time.Duration) error {
	if kind == FigureMemory {
		return errors.New("memory is not measured in time")
	}
	return p.keepFigure(kind, about, int64(took))
}

// KeepMemory keeps the most memory that something held at once, in bytes. That of
// Marshal with everything below it is kept by WatchComputerWith.
func (p *Project) KeepMemory(about string, bytes uint64) error {
	return p.keepFigure(FigureMemory, about, int64(bytes))
}

func (p *Project) keepFigure(kind FigureKind, about string, value int64) error {
	if value < 0 {
		return errors.New("a figure below zero was measured wrongly")
	}
	p.figuring.Lock()
	defer p.figuring.Unlock()
	r, _, err := get(p.figures, string(kind), about)
	if err != nil {
		r = Record{} // it is begun anew
	}
	return put(p.figures, Record{Kind: string(kind), Key: about, Bytes: figures.Read(r.Bytes).With(about, value)})
}

// Figures returns what was measured, by kind and then the one measured last at the
// end. When some cannot be read, the others are returned with the error.
func (p *Project) Figures() (all []Figure, failed error) {
	for _, kind := range figureKinds {
		found, err := list(p.figures, string(kind))
		failed = errors.Join(failed, err)
		for _, r := range found {
			l := figures.Read(r.Bytes)
			if len(l.All) == 0 {
				continue
			}
			f := Figure{Kind: kind, About: l.About, Count: len(l.All), Last: r.Time}
			usual, most := l.Middle()
			if kind == FigureMemory {
				f.UsualMemory, f.LargestMemory = uint64(usual), uint64(most)
			} else {
				f.Usual, f.Longest = time.Duration(usual), time.Duration(most)
			}
			all = append(all, f)
		}
	}
	return all, failed
}

// Silence measures the longest time in which one worker tells nothing. The sleep
// of the computer does not count.
type Silence struct {
	project *Project
	about   string

	mu      sync.Mutex
	since   time.Time
	longest time.Duration
	ended   bool
}

// FollowSilence begins with the worker's job; about is its engine.
func (p *Project) FollowSilence(about string) *Silence {
	return &Silence{project: p, about: about, since: time.Now()}
}

// Heard says that the worker told something. Waiting says that it waits for the
// user, until it is heard again: that is not its silence.
func (s *Silence) Heard() { s.next(time.Now()) }

// Waiting is explained at Heard.
func (s *Silence) Waiting() { s.next(time.Time{}) }

func (s *Silence) next(since time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.since.IsZero() {
		s.longest = max(s.longest, time.Since(s.since))
	}
	s.since = since
}

// End keeps the figure. Only the first call counts.
func (s *Silence) End() error {
	s.next(time.Time{})
	s.mu.Lock()
	ended := s.ended
	s.ended = true
	s.mu.Unlock()
	if ended {
		return nil
	}
	return s.project.KeepTime(FigureSilence, s.about, s.longest)
}
