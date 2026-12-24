package background

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Door is where terminals come in to this program. It belongs to the program
// and not to a project, which can change while it runs.
type Door struct {
	Address string

	version  string
	listener *net.UnixListener
	folder   string // made only for the door; "" when it lies where others do
	guests   chan *Guest
	done     chan struct{}
	greeting sync.WaitGroup

	mu     sync.Mutex
	shut   bool
	inside int    // guests, and those who are being greeted
	came   uint64 // counts them all
	once   sync.Once
}

// The path of a socket may not be longer on macOS. Linux allows four more.
const longestAddress = 103

// Open opens a door in dir, or in the system's folder for passing files when the
// path would be too long there.
func Open(dir, version string) (*Door, error) {
	d := &Door{version: version, guests: make(chan *Guest), done: make(chan struct{})}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	name := rand.Text()[:12] + ".door"
	d.Address = filepath.Join(dir, name)
	for _, short := range []string{"", "/tmp"} {
		if len(d.Address) <= longestAddress {
			break
		}
		if d.folder != "" {
			os.Remove(d.folder)
		}
		var err error
		if d.folder, err = os.MkdirTemp(short, "marshal-door-"); err != nil { // mode 0700
			return nil, err
		}
		d.Address = filepath.Join(d.folder, name)
	}
	var err error
	if d.listener, err = net.ListenUnix("unix", &net.UnixAddr{Name: d.Address, Net: "unix"}); err != nil {
		if d.folder != "" {
			os.Remove(d.folder)
		}
		return nil, err
	}
	_ = os.Chmod(d.Address, 0o600)
	d.greeting.Go(d.receive)
	return d, nil
}

// Guests gives everyone who comes in, until Close.
func (d *Door) Guests() <-chan *Guest { return d.guests }

func (d *Door) receive() {
	for {
		conn, err := d.listener.AcceptUnix()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // too many files are open, for example
			select {
			case <-time.After(time.Second):
				continue
			case <-d.done:
				return
			}
		}
		d.greeting.Go(func() { d.greet(conn) })
	}
}

func (d *Door) greet(conn *net.UnixConn) {
	if !d.enter() {
		answer(conn, reply{No: noEnding})
		conn.Close()
		return
	}
	g, no := receive(conn, d.version)
	if g == nil {
		answer(conn, reply{No: no})
		conn.Close()
		d.left()
		return
	}
	g.left = d.left
	select {
	case d.guests <- g:
	case <-g.gone:
		g.Leave()
	case <-d.done:
		g.Leave()
	}
}

func (d *Door) enter() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.shut {
		return false
	}
	d.inside++
	d.came++
	return true
}

func (d *Door) left() {
	d.mu.Lock()
	d.inside--
	d.mu.Unlock()
}

// Idle waits until nobody was inside and nothing was busy for the time after,
// and then lets nobody in any more. The time in which the computer sleeps does
// not count. The error is that of ctx.
func (d *Door) Idle(ctx context.Context, after, every time.Duration, busy func() bool) error {
	tick := time.NewTicker(every)
	defer tick.Stop()
	since, seen := time.Now(), uint64(0)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		works := busy()
		d.mu.Lock()
		// Whoever came and left between two looks needed it too.
		if works || d.inside > 0 || d.came != seen {
			since, seen = time.Now(), d.came
		}
		over := time.Since(since) >= after
		d.shut = d.shut || over
		d.mu.Unlock()
		if over {
			return nil
		}
	}
}

// Close lets nobody in any more and takes the door away. Guests who are inside
// stay until they are told to leave.
func (d *Door) Close() {
	d.once.Do(func() {
		d.mu.Lock()
		d.shut = true
		d.mu.Unlock()
		close(d.done)
		d.listener.Close() // it removes the socket
		if d.folder != "" {
			os.Remove(d.folder)
		}
		d.greeting.Wait()
		close(d.guests)
	})
}

// What is said through the door: one line of JSON each way at first, and one
// more when the guest has to leave.
const wire = 1

type hello struct {
	Wire int               `json:"wire"`
	Env  map[string]string `json:"env,omitempty"`
}

type reply struct {
	Welcome bool   `json:"welcome,omitempty"`
	Over    bool   `json:"over,omitempty"`
	No      string `json:"no,omitempty"`
	Version string `json:"version,omitempty"`
}

const (
	noEnding  = "ending"  // it ends just now
	noVersion = "version" // it speaks another way
	noSense   = "sense"   // it was not understood
)

func answer(conn *net.UnixConn, r reply) {
	data, _ := json.Marshal(r)
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, _ = conn.Write(append(data, '\n'))
}
