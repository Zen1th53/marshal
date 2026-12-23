package console

import (
	"context"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// FirstUseActions are optional controller capabilities. Copy follows
// copyToClipboard's confirmed vs unconfirmed delivery contract. CheckAgain
// refreshes the existing probe. Only a subsequent Board can change the rows.
type FirstUseActions struct {
	Copy       func(string) (confirmed bool, err error)
	CheckAgain func(context.Context) error
}

// FirstUseCard belongs to one client and session. The controller owns focus,
// launch gating and the draft. Reset to FirstUseCard{} on detach or rebinding.
// Serialize Update, Render, Key and completion on the UI loop.
type FirstUseCard struct {
	data        vm.FirstUse
	copy, check firstUseStatus
}

// FirstUseTarget is one command or link of the card and the key that copies it.
type FirstUseTarget struct {
	Key      rune
	Provider string
	Text     string
	Command  bool
}

// FirstUseTargets lists what the card offers to copy. The command checked on
// this host takes c; without one the first row does. 1 checks again, so the
// remaining rows count from 2.
func FirstUseTargets(data vm.FirstUse) []FirstUseTarget {
	var targets []FirstUseTarget
	add := func(id, text string, command bool) {
		key := 'c'
		if n := len(targets); n > 0 {
			key = '1' + rune(n)
		}
		targets = append(targets, FirstUseTarget{key, id, text, command})
	}
	if g := data.Guidance; g != nil {
		add(g.Provider, g.CopyCommand, true)
	}
	for _, e := range data.Engines {
		if text, command := data.RowInstall(e); text != "" {
			add(e.Provider, text, command)
		}
	}
	return targets
}

type firstUseRequest struct {
	run func(context.Context) string
}

type firstUseStatus struct {
	pending  *firstUseRequest
	feedback string
	until    time.Time
}

// Update accepts only the Board and a trusted platform snapshot (nil until
// available). Repeated paints of the same facts retain in-flight operations.
func (c *FirstUseCard) Update(b vm.Board, setup vm.PlatformSetup) {
	next := vm.ProjectFirstUse(b.Limits, setup)
	a, z := c.data.Guidance, next.Guidance
	if !slices.Equal(c.data.Engines, next.Engines) || (a == nil) != (z == nil) || (a != nil && *a != *z) {
		*c = FirstUseCard{data: next}
	}
	for _, s := range []*firstUseStatus{&c.copy, &c.check} {
		if !b.Now.Before(s.until) {
			s.feedback = ""
		}
	}
}

// FirstUseWork runs once off the UI loop. Post the returned completion to
// the UI loop with its current time. True requests a repaint.
type FirstUseWork func(context.Context) func(time.Time) bool

// Key receives only unmodified, unclaimed key presses after legacy routing.
// A nil job with handled=true suppresses repeat presses during an operation.
func (c *FirstUseCard) Key(v FirstUseView, key rune, actions FirstUseActions) (job FirstUseWork, handled bool) {
	if !v.Focused || len(c.Render(v, actions)) == 0 {
		return nil, false
	}
	switch key {
	default:
		targets := FirstUseTargets(c.data)
		i := slices.IndexFunc(targets, func(t FirstUseTarget) bool { return t.Key == key })
		if actions.Copy == nil || i < 0 {
			return nil, false
		}
		target := targets[i]
		return c.copy.begin(func(_ context.Context) string {
			confirmed, err := actions.Copy(target.Text)
			switch {
			case err != nil && !target.Command:
				return "Copy blocked. Select link."
			case err != nil:
				return "Copy blocked. Select command."
			case !confirmed:
				return "Sent. Select if paste fails."
			default:
				return "Copied"
			}
		}), true
	case '1':
		if actions.CheckAgain == nil {
			return nil, false
		}
		return c.check.begin(func(ctx context.Context) string {
			if actions.CheckAgain(ctx) != nil {
				return "Check failed. Try again."
			}
			return "Check complete"
		}), true
	}
}

func (s *firstUseStatus) begin(run func(context.Context) string) FirstUseWork {
	if s.pending != nil {
		return nil
	}
	request := &firstUseRequest{run: run}
	*s = firstUseStatus{pending: request}
	return func(ctx context.Context) func(time.Time) bool {
		message := ""
		if ctx.Err() == nil {
			message = request.run(ctx)
		}
		return func(now time.Time) bool {
			if s.pending != request {
				return false
			}
			*s = firstUseStatus{feedback: message, until: now.Add(1800 * time.Millisecond)}
			return true
		}
	}
}
