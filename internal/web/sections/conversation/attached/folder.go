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

// Clear removes unreferenced uploads from inactive folders of this project.
// Leave folders with unknown contents or an unverifiable lock alone.
func Clear(in string, referenced []string) {
	keep := map[string]bool{}
	for _, file := range referenced {
		keep[filepath.Dir(file)] = true
	}
	all, _ := os.ReadDir(in)
	for _, e := range all {
		path := filepath.Join(in, e.Name())
		if e.IsDir() && name.MatchString(e.Name()) && free(filepath.Join(path, held)) {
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
				if keep[dir] || os.RemoveAll(dir) != nil {
					left = true
				}
			}
			if !left {
				_ = os.RemoveAll(path)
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
