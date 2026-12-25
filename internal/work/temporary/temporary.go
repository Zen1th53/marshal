package temporary

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

const (
	held = "alive" // the file that is locked for as long as the folder is used
	made = "new"   // the same file until it is locked
)

// contents are the only things that this branch puts into such a folder. One with
// anything else in it is somebody else's.
var contents = map[string]bool{held: true, made: true, "work": true, "index": true, "index.lock": true}

var name = regexp.MustCompile(`^marshal-[0-9]+$`)

// Make makes a folder that only this user can open, in the system's own folder for such
// things, so that its path is short. It counts as used until remove is called or this
// process ends, in whatever way.
func Make() (folder string, remove func(), err error) {
	folder, err = os.MkdirTemp("", "marshal-")
	if err != nil {
		return "", nil, err
	}
	// Locked before it has its name, so that nobody sees it without its lock. Where no
	// lock can be had, the folder does without, and Clear judges it by its age.
	release := func() {}
	if f, err := os.OpenFile(filepath.Join(folder, made), os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		if lock(f) == nil && os.Rename(f.Name(), filepath.Join(folder, held)) == nil {
			release = func() { f.Close() }
		} else {
			f.Close()
			os.Remove(f.Name())
		}
	}
	return folder, func() { os.RemoveAll(folder); release() }, nil
}

const (
	fresh = time.Minute    // younger than this, somebody may still be making it
	stale = 24 * time.Hour // older than this, nobody reads a list of files any more
)

// Clear removes from the folder in those that Make, also that of an earlier version, has
// made for a process that does not live any more. All others stay as they are.
func Clear(in string) {
	all, _ := os.ReadDir(in)
	for _, e := range all {
		folder := filepath.Join(in, e.Name())
		if !e.IsDir() || !name.MatchString(e.Name()) || !left(folder) {
			continue
		}
		for c := range contents {
			os.Remove(filepath.Join(folder, c))
		}
		os.Remove(folder) // it stays when something else has come into it
	}
}

// left reports whether a folder is of this branch and nobody uses it.
func left(folder string) bool {
	info, err := os.Lstat(folder)
	if err != nil {
		return false
	}
	inside, err := os.ReadDir(folder) // that of another user cannot be read
	if err != nil || len(inside) == 0 {
		return false
	}
	has := map[string]bool{}
	for _, e := range inside {
		kind := os.FileMode(0)
		if e.Name() == "work" {
			kind = os.ModeSocket
		}
		if !contents[e.Name()] || e.Type() != kind {
			return false
		}
		has[e.Name()] = true
	}
	age := time.Since(info.ModTime())
	switch {
	case has[held]:
		return free(filepath.Join(folder, held))
	case age < fresh:
		return false
	case has["work"]: // an earlier version made it: nobody listens there any more
		guest, err := net.DialTimeout("unix", filepath.Join(folder, "work"), time.Second)
		if err == nil {
			guest.Close()
		}
		return errors.Is(err, syscall.ECONNREFUSED)
	}
	return age > stale
}
