package opennode

import (
	"errors"
	"os"
	"path/filepath"
)

// BeforeTrust takes a snapshot before Open can move an old project's records
// to another path. Two first starts must not import each other's new records.
func BeforeTrust(dir string, importWork func([]Project) error) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	unlock, err := lock(filepath.Join(dir, "open.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	known, _, err := readAll(dir)
	if err != nil {
		return err
	}
	return importWork(known)
}

// CheckFolder makes sure the question still names the folder we opened.
func CheckFolder(folder, sign string) error {
	now, err := resolve(folder)
	if err != nil || now != folder || signOf(now) != sign {
		return errors.New("The folder changed. Open it again.")
	}
	return nil
}
