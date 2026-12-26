package replace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Target remembers the executable at startup or after our last replacement.
type Target struct {
	program string
	info    os.FileInfo
}

// Capture resolves the executable path and records its identity.
func Capture(program string, err error) Target {
	if err != nil {
		return Target{}
	}
	real, err := filepath.EvalSymlinks(program)
	if err != nil {
		return Target{}
	}
	info, _ := os.Stat(real)
	return Target{real, info}
}

var Changed = errors.New("The installed Marshal has changed. Restart Marshal before updating it.")

func (t *Target) Unchanged() bool {
	now, err := os.Lstat(t.program)
	return err == nil && t.info != nil && os.SameFile(t.info, now) && t.info.Size() == now.Size() && t.info.ModTime().Equal(now.ModTime())
}

// Place holds the lock on the installed file until replacement or cancellation.
type Place struct {
	*Target
	old *os.File
	new *os.File
}

// Prepare locks the original program and reserves space beside it.
// Call Discard even after a successful replacement.
func (t *Target) Prepare() (*Place, error) {
	if t.info == nil || !t.info.Mode().IsRegular() {
		return nil, errors.New("Marshal could not find its own program file, so nothing was changed.")
	}
	if !t.Unchanged() {
		return nil, Changed
	}
	old, err := os.Open(t.program)
	if err != nil {
		return nil, Changed
	}
	if syscall.Flock(int(old.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		old.Close()
		return nil, errors.New("Marshal could not lock the installed program for updating.")
	}
	locked, err := old.Stat()
	if err != nil || !os.SameFile(t.info, locked) || !t.Unchanged() {
		old.Close()
		return nil, Changed
	}
	folder := filepath.Dir(t.program)
	file, err := os.CreateTemp(folder, ".marshal-update-*")
	if err != nil {
		old.Close()
		return nil, fmt.Errorf("Marshal cannot be updated here, because you may not write in the folder %s.", folder)
	}
	return &Place{Target: t, old: old, new: file}, nil
}

// Discard releases the lock and removes any unfinished download.
func (p *Place) Discard() {
	p.old.Close()
	p.new.Close()
	os.Remove(p.new.Name())
}

// Put writes the new program and gives it the old one's name in one step, so
// that there is a whole program under this name at every moment. The old one
// stays beside it; its path is returned.
func (p *Place) Put(content []byte, now time.Time) (kept string, err error) {
	_, err = p.new.Write(content)
	if err == nil {
		err = p.new.Chmod(p.info.Mode().Perm() | 0o100)
	}
	if err == nil {
		err = p.new.Sync()
	}
	var installed os.FileInfo
	if err == nil {
		installed, err = p.new.Stat()
	}
	if closing := p.new.Close(); err == nil {
		err = closing
	}
	if err != nil {
		return "", errors.New("The new program could not be written, so nothing was changed.")
	}
	if !p.Unchanged() {
		return "", Changed
	}
	kept = p.program + "." + now.Format("20060102-150405")
	if err := keep(p.program, kept); err != nil {
		return "", errors.New("The old program could not be kept, so nothing was changed.")
	}
	if !p.Unchanged() {
		os.Remove(kept)
		return "", Changed
	}
	if err := os.Rename(p.new.Name(), p.program); err != nil {
		os.Remove(kept)
		return "", errors.New("The old program could not be replaced, so nothing was changed.")
	}
	p.info = installed
	return kept, nil
}

// keep gives a file a second name, or copies it where that is not possible. It
// never overwrites.
func keep(from, to string) error {
	err := os.Link(from, to)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closing := out.Close(); err == nil {
		err = closing
	}
	if err != nil {
		os.Remove(to)
	}
	return err
}
