package replace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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
	old    *os.File
	new    *os.File
	staged os.FileInfo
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
	// Only the holder of this program's lock can have a live staging file.
	prefix := "." + filepath.Base(t.program) + "-update-"
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), prefix)
		if _, err := strconv.ParseUint(suffix, 10, 32); ok && err == nil && entry.Type().IsRegular() {
			os.Remove(filepath.Join(folder, entry.Name()))
		}
	}
	file, err := os.CreateTemp(folder, prefix+"*")
	if err != nil {
		old.Close()
		return nil, fmt.Errorf("Marshal could not create an update file in %s.", folder)
	}
	staged, err := file.Stat()
	if err != nil {
		file.Close()
		old.Close()
		return nil, errors.New("Marshal could not inspect the update file.")
	}
	return &Place{Target: t, old: old, new: file, staged: staged}, nil
}

// Discard releases the lock and removes any unfinished download.
func (p *Place) Discard() {
	p.new.Close()
	if p.ownsStage() {
		os.Remove(p.new.Name())
	}
	p.old.Close()
}

func (p *Place) ownsStage() bool {
	info, err := os.Lstat(p.new.Name())
	return err == nil && os.SameFile(info, p.staged)
}

// Put writes the new program and gives it the old one's name in one step, so
// that there is a whole program under this name at every moment. The old one
// stays beside it; its path is returned.
func (p *Place) Put(ctx context.Context, content []byte, now time.Time) (kept string, err error) {
	if !p.ownsStage() || len(content) == 0 {
		return "", Changed
	}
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
	if !p.Unchanged() || !p.ownsStage() || installed.Size() != int64(len(content)) {
		return "", Changed
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	kept = p.program + "." + now.Format("20060102-150405")
	err = os.Link(p.program, kept)
	created := true
	if errors.Is(err, os.ErrExist) {
		// An interruption after making the backup can leave this link in place.
		if info, e := os.Lstat(kept); e == nil && os.SameFile(info, p.info) {
			err = nil
			created = false
		} else {
			kept += now.Format(".000000000")
			err = os.Link(p.program, kept)
		}
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		err = p.copyBackup(kept)
	}
	if err != nil {
		return "", errors.New("The old program could not be kept, so nothing was changed.")
	}
	backup := kept
	defer func() {
		if created && err != nil {
			os.Remove(backup)
		}
	}()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if !p.Unchanged() || !p.ownsStage() {
		return "", Changed
	}
	if err := os.Rename(p.new.Name(), p.program); err != nil {
		return "", errors.New("Marshal could not replace the installed program.")
	}
	p.info = installed
	return kept, nil
}

// DropOlder removes the programs that earlier updates kept, after Put has kept
// this one, and says whether there were any. Files that are not such a program
// stay, and so does one that cannot be removed: the update itself is done.
func (p *Place) DropOlder(kept string, program func(path string) bool) bool {
	folder, name := filepath.Split(p.program)
	old := regexp.MustCompile("^" + regexp.QuoteMeta(name) + `\.[0-9]{8}-[0-9]{6}(\.[0-9]{9})?$`)
	entries, _ := os.ReadDir(folder)
	dropped := false
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		// A later name belongs to an update that ran after this one.
		if entry.Type().IsRegular() && old.MatchString(entry.Name()) && path < kept && program(path) && os.Remove(path) == nil {
			dropped = true
		}
	}
	return dropped
}

// On file systems without hard links, finish the copy under a temporary
// name while holding the program lock. A partial copy is never a backup.
func (p *Place) copyBackup(path string) error {
	out, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(p.program)+"-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	_, err = io.Copy(out, io.NewSectionReader(p.old, 0, p.info.Size()))
	if err == nil {
		err = out.Chmod(p.info.Mode().Perm())
	}
	if err == nil {
		err = out.Sync()
	}
	if closing := out.Close(); err == nil {
		err = closing
	}
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return os.ErrExist
	}
	return os.Rename(out.Name(), path)
}
