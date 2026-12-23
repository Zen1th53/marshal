package chattransport

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// ErrTurnBusy means that another turn is still running. The new one was not
// sent and can safely be tried again.
var ErrTurnBusy = errors.New("another chat turn is still running")

// NewTurn is a message with a new ID.
func NewTurn(text string) Turn {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return Turn{ID: hex.EncodeToString(b[:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" + hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" + hex.EncodeToString(b[10:]), Text: text}
}

// Outbox is a file with one message that is not known to have arrived. Nothing
// sends it again: the owner settles it. A file of an earlier version can also
// list messages that were settled or given up; they stay in it.
type Outbox struct {
	mu    sync.Mutex
	path  string
	state outbox
}

type outbox struct {
	Version   int
	Pending   *Turn
	Completed []string
	Abandoned []Turn
}

// OpenOutbox reads the file at path. A missing file is an empty outbox.
func OpenOutbox(path string) (*Outbox, error) {
	o := &Outbox{path: path, state: outbox{Version: 1}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return o, nil
	}
	if err != nil {
		return nil, err
	}
	var saved outbox
	if err = json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("read chat outbox: %w", err)
	}
	if saved.Version != 1 {
		return nil, errors.New("unsupported chat outbox version")
	}
	if saved.Pending != nil && (saved.Pending.ID == "" || saved.Pending.Text == "") {
		return nil, errors.New("invalid pending chat message")
	}
	o.state = saved
	return o, nil
}

// Pending is the message in the outbox, or nil.
func (o *Outbox) Pending() *Turn {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.state.Pending == nil {
		return nil
	}
	t := *o.state.Pending
	return &t
}

// Save puts a message into an empty outbox. One that was settled stays settled.
func (o *Outbox) Save(t Turn) error {
	if t.ID == "" {
		return Refuse(errors.New("owner message requires an ID"))
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if slices.Contains(o.state.Completed, t.ID) {
		return nil
	}
	if o.state.Pending != nil {
		return Refuse(fmt.Errorf("message %s is still in the outbox", o.state.Pending.ID))
	}
	o.state.Pending = &t
	if err := o.write(); err != nil {
		o.state.Pending = nil
		return Refuse(err)
	}
	return nil
}

// Resolve settles the message after the owner checked what became of it. It
// sends nothing.
func (o *Outbox) Resolve(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.state.Pending == nil || o.state.Pending.ID != id {
		return errors.New("pending message ID does not match")
	}
	old := o.state
	o.state.Pending = nil
	o.state.Completed = append(append([]string(nil), o.state.Completed...), id)
	if err := o.write(); err != nil {
		o.state = old
		return err
	}
	return nil
}

func (o *Outbox) write() error {
	if err := os.MkdirAll(filepath.Dir(o.path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(o.state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(o.path), ".chat-outbox-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), o.path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(o.path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
