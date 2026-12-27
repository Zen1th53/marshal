package played

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const (
	notThere    = "The file is not there."
	cannotWrite = "The file cannot be written."
	changed     = "The file has changed in the meantime."
)

func (t *turn) read(path string) (string, string) {
	root, err := os.OpenRoot(t.folder)
	if err != nil {
		return "", "The project folder cannot be opened."
	}
	defer root.Close()
	path = filepath.FromSlash(path)
	info, err := root.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", notThere
	}
	if err == nil && info.Mode().IsRegular() {
		if data, err := root.ReadFile(path); err == nil {
			return string(data), ""
		}
	}
	return "", "The file cannot be read."
}

// Stage the entire edit beside its destination. Only the final check and
// rename need to exclude another Marshal editing the same folder.
func (t *turn) edit(path, before string, missing bool, body io.Reader) string {
	root, err := os.OpenRoot(t.folder)
	if err != nil {
		return cannotWrite
	}
	defer root.Close()
	path = filepath.FromSlash(path)
	parent, name := filepath.Split(path)
	if parent == "" {
		parent = "."
	}
	if root.MkdirAll(parent, 0755) != nil {
		return cannotWrite
	}
	dir, err := root.OpenRoot(parent)
	if err != nil {
		return cannotWrite
	}
	defer dir.Close()
	temp := ".played-" + rand.Text()
	f, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return cannotWrite
	}
	defer dir.Remove(temp)
	_, err = io.Copy(f, body)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return cannotWrite
	}
	lock, err := dir.Open(".")
	if err != nil {
		return cannotWrite
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "The folder is busy, so the file was not changed."
	}
	if t.ctx.Err() != nil {
		return "The edit was stopped."
	}
	if missing {
		if err := dir.Link(temp, name); errors.Is(err, os.ErrExist) {
			return changed
		} else if err != nil {
			return cannotWrite
		}
		return ""
	}
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return changed
	}
	current, err := dir.ReadFile(name)
	if err != nil || string(current) != before {
		return changed
	}
	if info.Mode().Perm()&0222 == 0 || dir.Chmod(temp, info.Mode().Perm()) != nil || dir.Rename(temp, name) != nil {
		return cannotWrite
	}
	return ""
}
