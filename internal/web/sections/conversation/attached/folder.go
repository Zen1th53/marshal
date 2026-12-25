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

// Make makes a folder that only this user can open. It counts as used until Remove is
// called or this process ends, in whatever way.
func Make() (*Folder, error) {
	path, err := os.MkdirTemp("", "marshal-files-")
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

// Remove takes the folder away with all its files.
func (f *Folder) Remove() {
	_ = os.RemoveAll(f.Path)
	if f.lock != nil {
		f.lock.Close()
	}
}

// Clear removes from the folder in those that Make has made for a process that does not
// live any more. One without its lock, or with anything else in it, stays as it is.
func Clear(in string) {
	all, _ := os.ReadDir(in)
	for _, e := range all {
		path := filepath.Join(in, e.Name())
		if e.IsDir() && name.MatchString(e.Name()) && free(filepath.Join(path, held)) && ours(path) {
			_ = os.RemoveAll(path)
		}
	}
}

func ours(path string) bool {
	inside, err := os.ReadDir(path)
	for _, e := range inside {
		if !(e.Name() == held && e.Type().IsRegular() || e.IsDir() && each.MatchString(e.Name())) {
			return false
		}
	}
	return err == nil
}
