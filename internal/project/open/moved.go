package opennode

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// onlyGone returns the ID of the one known project whose folder is gone, or "" when
// there is none, or more than one.
func onlyGone(known []Project) string {
	id := ""
	var seen []string
	for _, p := range known { // the newest first, which is the project of its folder
		if slices.Contains(seen, p.Folder) {
			continue
		}
		seen = append(seen, p.Folder)
		if !gone(p.Folder) {
			continue
		}
		if id != "" {
			return ""
		}
		id = p.ID
	}
	return id
}

func gone(folder string) bool {
	_, err := os.Stat(folder)
	return errors.Is(err, fs.ErrNotExist)
}

// MaybeMoved returns the project that the one with this id may be, as long as nobody
// answered and its folder is gone.
func MaybeMoved(dir, id string) (was Project, ok bool, err error) {
	_, was, ok, err = maybe(dir, id)
	return was, ok, err
}

func maybe(dir, id string) (is, was Project, ok bool, err error) {
	known, _, err := readAll(dir)
	if err != nil {
		return is, was, false, err
	}
	at := slices.IndexFunc(known, func(p Project) bool { return p.ID == id })
	if at < 0 {
		return is, was, false, errors.New("The project is no longer known.")
	}
	is = known[at]
	at = slices.IndexFunc(known, func(p Project) bool { return is.Maybe != "" && p.ID == is.Maybe })
	if at < 0 || !gone(known[at].Folder) {
		return is, was, false, nil
	}
	return is, known[at], true, nil
}

// AnswerMoved ends the question. With yes the former project is from now on that of
// the folder, and take is called with it just before; an error of take ends it all.
func AnswerMoved(dir, id string, yes bool, take func(was Project) error) error {
	unlock, err := lock(filepath.Join(dir, "open.lock"))
	if err != nil {
		return errors.New("The list of projects cannot be locked.")
	}
	defer unlock()
	is, was, ok, err := maybe(dir, id)
	if err != nil {
		return err
	}
	if yes {
		if !ok {
			return errors.New("The former project can no longer be taken over here.")
		}
		if err := take(was); err != nil {
			return err
		}
		was.Folder, was.Marker, was.Sign = is.Folder, is.Marker, is.Sign
		// Of two projects of one folder the one opened last counts.
		if was.Opened = time.Now().UTC(); !was.Opened.After(is.Opened) {
			was.Opened = is.Opened.Add(time.Microsecond)
		}
		if err := save(dir, was); err != nil {
			return errors.New("The project cannot be remembered.")
		}
	}
	is.Maybe = ""
	if err := save(dir, is); err != nil && !yes { // after yes there is nothing to ask in any case
		return errors.New("The answer cannot be saved.")
	}
	return nil
}
