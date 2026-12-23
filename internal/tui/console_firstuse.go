package tui

import (
	"context"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// consoleFirstUse binds the Console first-use card to the workspace: the
// Board's readiness rows, the host's program check and the clipboard. One per
// Console session. It never installs or runs a command it shows. The first
// paint asks for one program check when this process has none yet; it only
// looks for programs on PATH, never in the project.
//
// The shell owner calls, on the UI loop only:
//   - View in the first-use slot; nil keeps the existing screen;
//   - Key after every higher-priority handler, with Focused set only while
//     the card owns the Console keys;
//   - Close on detach, when the Console is left or the session changes. The
//     same value may be used again afterwards.
type consoleFirstUse struct {
	w    *Workspace
	card console.FirstUseCard
	// checked is set once this session asked for the first program check.
	checked bool
	// looked is when the programs were last looked for because one was missing.
	looked time.Time

	// ctx covers the session's jobs; Close cancels it.
	ctx    context.Context
	cancel context.CancelFunc

	// done holds finished jobs until the UI loop applies them.
	mu   sync.Mutex
	done []func(time.Time) bool
}

func (w *Workspace) newConsoleFirstUse() *consoleFirstUse {
	return &consoleFirstUse{w: w}
}

// View paints the card for the current Board, or returns nil when there is
// nothing to say, no room, or the launch is blocked.
func (f *consoleFirstUse) View(v console.FirstUseView) []string {
	return f.card.Render(f.update(v), f.actions())
}

// Key offers one key to the card. A false result passes the key on to the
// old key map unchanged.
func (f *consoleFirstUse) Key(v console.FirstUseView, event KeyEvent) bool {
	// Pasted text is never a deliberate key.
	if event.Type != KeyRune || event.Burst {
		return false
	}
	job, handled := f.card.Key(f.update(v), event.Rune, f.actions())
	if job != nil {
		f.start(job)
	}
	return handled
}

// Close cancels the running jobs and forgets the card, so a late result
// changes nothing.
func (f *consoleFirstUse) Close() {
	if f.cancel != nil {
		f.cancel()
	}
	f.ctx, f.cancel, f.checked, f.looked = nil, nil, false, time.Time{}
	f.card = console.FirstUseCard{}
	f.mu.Lock()
	f.done = nil
	f.mu.Unlock()
}

// update applies finished jobs, then the current Board, and returns v with
// the workspace's own launch gate.
func (f *consoleFirstUse) update(v console.FirstUseView) console.FirstUseView {
	f.mu.Lock()
	done := f.done
	f.done = nil
	f.mu.Unlock()
	for _, finish := range done {
		finish(time.Now())
	}
	f.card.Update(f.w.boardV2(), f.source())
	v.LaunchBlocked = f.w.launchBlocked()
	return v
}

// source is the latest program check, read on every update so that one
// finished by Check again or by the Web Board shows here too.
func (f *consoleFirstUse) source() vm.PlatformSetup {
	if s := setup.Current(); s != nil {
		f.lookForMissing(s)
		return s
	}
	if !f.checked {
		f.checked = f.w.startBackground(context.Background(), func(context.Context) {
			s := setup.Check()
			// A check finished meanwhile is newer.
			if setup.Current() == nil {
				setup.Publish(s)
			}
			f.w.requestRepaint()
		})
	}
	return nil
}

// firstUseLook is how often a program the card calls missing is looked for again.
const firstUseLook = 5 * time.Second

// lookForMissing notices that a missing engine was installed. The Web Board's
// Check again runs in the project's background process, so this window learns of
// it only by its own look at PATH.
func (f *consoleFirstUse) lookForMissing(s *setup.Snapshot) {
	now := time.Now()
	if f.looked.IsZero() {
		f.looked = now
	}
	if now.Sub(f.looked) < firstUseLook {
		return
	}
	f.looked = now
	f.w.startBackground(context.Background(), func(context.Context) {
		for _, name := range v2ProviderOrder {
			if !s.Missing(name) {
				continue
			}
			if _, err := v2ProbeParts.lookPath(name); err == nil {
				f.w.findEngines()
				f.w.tellHostToLook()
				return
			}
		}
	})
}

func (f *consoleFirstUse) actions() console.FirstUseActions {
	return console.FirstUseActions{
		// The Board's one clipboard path, which a test can replace.
		Copy:       func(text string) (bool, error) { return f.w.copyBoardLink(text) },
		CheckAgain: func(ctx context.Context) error {
			err := f.w.recheckFirstUse(ctx)
			f.w.tellHostToLook()
			return err
		},
	}
}

// start runs a job off the UI loop and queues its result for the next paint.
func (f *consoleFirstUse) start(job console.FirstUseWork) {
	if f.ctx == nil {
		f.ctx, f.cancel = context.WithCancel(context.Background())
	}
	session := f.ctx
	if f.w.startBackground(session, func(ctx context.Context) {
		finish := job(ctx)
		f.mu.Lock()
		// Close cancels the session before it clears the queue.
		if session.Err() == nil {
			f.done = append(f.done, finish)
		}
		f.mu.Unlock()
		f.w.requestRepaint()
	}) {
		f.w.requestRepaint()
		return
	}
	// The workspace is closing: settle the card without running the job.
	cancelled, cancel := context.WithCancel(session)
	cancel()
	job(cancelled)(time.Now())
}
