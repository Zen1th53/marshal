package attached

import (
	"os"
	"path/filepath"
	"regexp"
)

const (
	held = "alive" // the file that is locked for as long as the folder is used
	made = "new"   // the same file until it is locked
)

var (
	name = regexp.MustCompile(`^marshal-files-[0-9]+$`)
	each = regexp.MustCompile(`^file-[0-9]+$`) // the folder of one file
)

// Folder is where the files wait that a page has sent.
type Folder struct {
	Path string
	lock *os.File // nil where no lock can be had
}

// Make makes a folder that only this user can open. It counts as used until Release is
// called or this process ends, in whatever way.
func Make(in string) (*Folder, error) {
	if err := os.MkdirAll(in, 0700); err != nil {
		return nil, err
	}
	path, err := os.MkdirTemp(in, "marshal-files-")
	if err != nil {
		return nil, err
	}
	out := &Folder{Path: path}
	// Locked before it has its name, so that nobody sees it without its lock.
	if f, err := os.OpenFile(filepath.Join(path, made), os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		if lock(f) == nil && os.Rename(f.Name(), filepath.Join(path, held)) == nil {
			out.lock = f
		} else {
			f.Close()
			os.Remove(f.Name())
		}
	}
	return out, nil
}

// Release leaves the files available for waiting messages and retries.
func (f *Folder) Release() {
	if f.lock != nil {
		f.lock.Close()
	}
}

// Folders are upload directories whose owners have already exited.
type Folders []string

// Inactive excludes folders still in use or without a verifiable lock.
func Inactive(in string) Folders {
	var idle Folders
	all, _ := os.ReadDir(in)
	for _, e := range all {
		path := filepath.Join(in, e.Name())
		if e.IsDir() && name.MatchString(e.Name()) && free(filepath.Join(path, held)) {
			idle = append(idle, path)
		}
	}
	return idle
}

// Clear removes only files without a reference in the newer inventory.
func (idle Folders) Clear(referenced []string) {
	keep := map[string]bool{}
	for _, file := range referenced {
		// Compare the generated folder names, since the same storage
		// directory can be opened through a different path.
		dir := filepath.Dir(file)
		keep[filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir))] = true
	}
	for _, path := range idle {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() || !free(filepath.Join(path, held)) {
			continue
		}
		inside, err := os.ReadDir(path)
		if err != nil || !ours(inside) {
			continue
		}
		left := false
		for _, item := range inside {
			if !item.IsDir() {
				continue
			}
			dir := filepath.Join(path, item.Name())
			if keep[filepath.Join(filepath.Base(path), item.Name())] || os.RemoveAll(dir) != nil {
				left = true
			}
		}
		if !left {
			// Only the lock should remain. Never remove unexpected additions.
			if os.Remove(filepath.Join(path, held)) == nil {
				_ = os.Remove(path)
			}
		}
	}
}

func ours(inside []os.DirEntry) bool {
	for _, e := range inside {
		if !(e.Name() == held && e.Type().IsRegular() || e.IsDir() && each.MatchString(e.Name())) {
			return false
		}
	}
	return true
}
