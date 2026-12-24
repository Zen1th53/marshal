package project

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/project/background"
	"github.com/Zen1th53/marshal/internal/project/running"
)

// A Marshal in the background has no terminal of its own. The user's terminal
// starts it, or finds the one that runs for the folder, and lends it itself: the
// window is drawn by the one in the background. So closing the terminal ends one
// window and no work, and the next start shows the same Marshal again.

var (
	// ErrInBackground says that another Marshal runs in the background for the
	// folder already.
	ErrInBackground = errors.New("a Marshal runs in the background for this folder already")
	// ErrBackgroundLost says that the Marshal in the background ended while it had
	// the terminal. Its text is for the user.
	ErrBackgroundLost = background.ErrLost
	// ErrBackgroundOther says that the Marshal in the background is another
	// version, which cannot take this terminal. Its text is for the user.
	ErrBackgroundOther = background.ErrOther
)

// Guest is a terminal that was lent to the Marshal in the background.
type Guest = background.Guest

// Door is where terminals come in to this program, when it runs in the
// background. It belongs to the program: it stays when another project is opened.
type Door struct {
	head *Head
	dir  string
	door *background.Door

	mu      sync.Mutex
	project string // the ID of the claimed one
	release func()
	in      *Presence // where the door was told
	version string
}

// OpenDoor opens the door of this program. version is told to those who find it.
// Nobody finds it before Tell.
func (h *Head) OpenDoor(version string) (*Door, error) {
	dir, err := h.runningDir()
	if err != nil {
		return nil, err
	}
	d, err := background.Open(dir, version)
	if err != nil {
		return nil, fmt.Errorf("Marshal cannot run in the background: %w", err)
	}
	return &Door{head: h, dir: dir, door: d, version: version}, nil
}

// Claim makes this program the one in the background for a folder. Call it before
// anything else of the project is opened, and again before another folder is
// opened; the one before is then given up. When another program is ending there, it
// waits for that. ErrInBackground says that another one is there and stays: then
// this program has nothing to do. After an error the claim before still holds.
func (d *Door) Claim(ctx context.Context, folder string) error {
	p, err := d.head.Open(folder)
	if err != nil {
		return err
	}
	d.mu.Lock()
	same := d.project == p.ID
	d.mu.Unlock()
	for wait := time.Now(); !same; {
		release, free, err := background.Claim(d.dir, p.ID)
		if err != nil {
			return fmt.Errorf("Marshal cannot run in the background: %w", err)
		}
		if free {
			d.mu.Lock()
			if d.release != nil {
				d.release()
			}
			d.project, d.release = p.ID, release
			d.mu.Unlock()
			return nil
		}
		if _, there, err := p.Background(); there || err != nil || time.Since(wait) > endingFor {
			return errors.Join(ErrInBackground, err)
		}
		if err := pause(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Tell lets others find the door under this presence. Call it when windows can be
// shown, after Claim, and again for each new presence. Leave of the presence takes
// it back.
func (d *Door) Tell(in *Presence) error {
	d.mu.Lock()
	d.in = in
	d.mu.Unlock()
	return in.entry.TellDoor(d.door.Address, d.version)
}

// Guests gives every terminal that comes in, until Close. Several can be there at
// once, each with a window of its own. Call Leave of each when its window has
// closed, and close its window when it is Gone.
func (d *Door) Guests() <-chan *Guest { return d.door.Guests() }

// Idle waits until this program is no longer needed: for five minutes no terminal
// was here and busy said false. busy tells whether a reply or a job runs, a
// question or a limit is waited for, or a page is open in a browser; it is asked
// every two seconds. When Idle returns nil nobody comes in any more, and the
// program should end. The error is that of ctx.
func (d *Door) Idle(ctx context.Context, busy func() bool) error {
	return d.idle(ctx, 5*time.Minute, 2*time.Second, busy)
}

func (d *Door) idle(ctx context.Context, after, every time.Duration, busy func() bool) error {
	if err := d.door.Idle(ctx, after, every, busy); err != nil {
		return err
	}
	d.takeBack()
	return nil
}

func (d *Door) takeBack() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.in != nil {
		_ = d.in.entry.TellDoor("", "") // it may have left already
		d.in = nil
	}
}

// Close takes the door away and gives up the claim. Call it at the end, after
// everything of the project was closed: the next Marshal may begin then.
func (d *Door) Close() {
	d.takeBack()
	d.door.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.release != nil {
		d.release()
		d.project, d.release = "", nil
	}
}

// Background is a Marshal that runs in the background for this folder.
type Background struct {
	Started time.Time
	Version string
	Web     string // the address of its Web window; "" when it told none

	door string
}

// Background finds the one that runs for this folder, and starts none.
func (p *Project) Background() (b Background, found bool, err error) {
	all, err := running.List(p.running, p.cutOff)
	for _, m := range all {
		if m.Project == p.ID && m.Door != "" {
			b, found = Background{Started: m.Started, Version: m.Version, Web: m.Web, door: m.Door}, true
		}
	}
	return b, found, err
}

const (
	startingFor = 30 * time.Second // how long a start may take
	endingFor   = 15 * time.Second // how long an end may take
)

// StartBackground finds the one that runs for this folder, or starts this program
// anew with args, apart from the terminal, and waits until it can be joined. What
// is started has to open a door, claim the folder it runs in and tell the door.
// The error is a sentence for the user.
func (p *Project) StartBackground(ctx context.Context, args ...string) (Background, error) {
	return p.startBackground(ctx, func() (*background.Begun, error) {
		program, err := os.Executable()
		if err != nil {
			return nil, err
		}
		return background.Begin(program, args, p.Folder, filepath.Join(p.home, "background.log"))
	})
}

func (p *Project) startBackground(ctx context.Context, begin func() (*background.Begun, error)) (Background, error) {
	b, found, err := p.Background()
	if found || err != nil {
		return b, err
	}
	begun, err := begin()
	if err != nil {
		return b, fmt.Errorf("Marshal cannot be started in the background: %w", err)
	}
	ended := begun.Ended
	for since := time.Now(); time.Since(since) < startingFor; {
		if b, found, err = p.Background(); found || err != nil {
			return b, err
		}
		select {
		case <-ended:
			// It is also right that it ended when another one was faster. That one is
			// there soon.
			if said := begun.Said(); said != "" && said != ErrInBackground.Error() {
				return b, errors.New("The Marshal in the background did not start: " + said)
			}
			ended, since = nil, time.Now().Add(-startingFor/2)
		default:
		}
		if err := pause(ctx); err != nil {
			return b, err
		}
	}
	return b, errors.New("The Marshal in the background does not answer.")
}

// ShowBackground shows the window of the Marshal in the background in this
// terminal and starts one when none runs, as StartBackground. It returns when the
// user has left that window; that Marshal may go on. When ctx ends, the terminal
// is given back too. Nothing else may read from in meanwhile. The error is a
// sentence for the user.
func (p *Project) ShowBackground(ctx context.Context, in, out *os.File, args ...string) error {
	return p.showBackground(ctx, in, out, func() (Background, error) { return p.StartBackground(ctx, args...) })
}

func (p *Project) showBackground(ctx context.Context, in, out *os.File, find func() (Background, error)) error {
	for since := time.Now(); ; {
		b, err := find()
		if err != nil {
			return err
		}
		err = background.Lend(ctx, b.door, in, out)
		if !errors.Is(err, background.ErrNobody) || time.Since(since) > endingFor {
			return err
		}
		// It ended just now. The next one waits until it is gone.
		if err := pause(ctx); err != nil {
			return err
		}
	}
}

// IsTerminal says whether ShowBackground can lend this file: without a terminal
// there is no window to show.
func IsTerminal(f *os.File) bool { return background.IsTerminal(f) }

// pause is the time between two looks.
func pause(ctx context.Context) error {
	select {
	case <-time.After(50 * time.Millisecond):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Head) runningDir() (string, error) {
	dir, err := h.kept()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "running"), nil
}
