package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Restore puts a copy in the place of what home has now. The whole copy is
// checked before anything is touched. What is there now is first saved as a copy
// of its own, which is returned, so that the way back is the same click. An
// interrupted rollback keeps its plan for the next opening. A named place that was not there when the
// copy was made is not there afterwards either.
//
// The journal is brought back only when there is none: what happened since then
// did happen. now says which project home belongs to. stay is given the folder with
// the unpacked records, before they take their place, to put into it what outlasts this.
func (s *Shelf) Restore(id, home string, now Manifest, validRecord func(string) bool, stay func(records string) error) (before Copy, err error) {
	file, err := s.find(id)
	if err != nil {
		return Copy{}, plain(err, "Marshal could not find the copy.")
	}
	stage, err := os.MkdirTemp(home, ".stage-*")
	if err != nil {
		return Copy{}, errors.New("Marshal could not make room to unpack the copy.")
	}
	defer os.RemoveAll(stage)
	fresh := filepath.Join(stage, "new")
	m, err := check(file, func(name string, in io.Reader) error {
		file := filepath.Join(fresh, filepath.FromSlash(name))
		if err := unpack(file, in); err != nil {
			return err
		}
		if recordName.MatchString(name) && !validRecord(file) {
			return ErrDamaged
		}
		return nil
	})
	if err != nil {
		return Copy{}, plain(err, "Marshal could not unpack the copy.")
	}
	if stay(filepath.Join(fresh, records)) != nil {
		return Copy{}, errors.New("Marshal could not keep what has to outlast a restore, so nothing was brought back.")
	}
	named := slices.Concat(m.Places, m.Absent)
	// A named directory also covers any missing children.
	slices.Sort(named)
	now.Places, now.Safety = named, true
	if before, err = s.Save(home, now); err != nil {
		return Copy{}, err
	}

	names := []string{records}
	for _, p := range named {
		if !covered(names, path.Join(places, p)) {
			names = append(names, path.Join(places, p))
		}
	}
	if _, err := os.Lstat(filepath.Join(home, journal)); errors.Is(err, fs.ErrNotExist) {
		names = append(names, journal)
	}
	var plan []part
	for _, name := range names {
		had, err := exists(filepath.Join(home, name))
		if err != nil {
			return before, errors.New("Marshal could not inspect the current project data.")
		}
		plan = append(plan, part{name, had})
	}
	f, err := os.OpenFile(filepath.Join(stage, "plan"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		data, errEncode := json.Marshal(plan)
		sum := sha256.Sum256(data)
		_, errWrite := f.Write(append(sum[:], data...))
		err = errors.Join(errEncode, errWrite, f.Sync(), f.Close())
	}
	active := filepath.Join(home, pending)
	if err != nil || Pending(home) || os.Rename(stage, active) != nil {
		return before, errors.New("Marshal could not save the restore instructions.")
	}

	// Publish the complete plan before moving anything. Retire it with
	// one rename only after every part is in place.
	for _, p := range plan {
		if err = p.install(home, active); err != nil {
			break
		}
	}
	if err == nil {
		err = os.Rename(active, stage)
	}
	if err != nil {
		if err := Recover(home); err != nil {
			return before, err
		}
		return before, errors.New("Marshal could not restore the copy and kept the previous data.")
	}
	return before, nil
}

const pending = ".restoring"

type part struct {
	Name string
	Had  bool
}

func covered(names []string, name string) bool {
	return slices.ContainsFunc(names, func(parent string) bool { return parent == name || strings.HasPrefix(name, parent+"/") })
}

func exists(file string) (bool, error) {
	_, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func move(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func (p part) install(home, active string) error {
	live := filepath.Join(home, p.Name)
	if p.Had {
		if err := move(live, filepath.Join(active, "old", p.Name)); err != nil {
			return err
		}
	}
	fresh := filepath.Join(active, "new", p.Name)
	if ok, err := exists(fresh); err != nil || !ok {
		return err
	}
	return move(fresh, live)
}

// CheckEarlier detects abandoned work from versions without a saved plan.
// There is no safe way to infer which missing parts were absent originally.
func CheckEarlier(home string) error {
	entries, err := os.ReadDir(home)
	if err != nil {
		return errors.New("Marshal could not check for an interrupted restore.")
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), ".restore-") {
			return errors.New("An older restore was interrupted and needs recovery before this project can open.")
		}
	}
	return nil
}

// Pending also stops helpers that opened the project before a crash.
func Pending(home string) bool {
	ok, err := exists(filepath.Join(home, pending))
	return ok || err != nil
}

var interrupted = errors.New("Marshal could not undo an interrupted restore and kept the recovery files.")

// Recover runs under the same locks as Restore. Every reverse move can
// itself be interrupted. An original already back has no entry in old.
func Recover(home string) error {
	if !Pending(home) {
		return nil
	}
	active := filepath.Join(home, pending)
	data, err := os.ReadFile(filepath.Join(active, "plan"))
	var plan []part
	if err != nil || len(data) <= sha256.Size {
		return interrupted
	}
	sum := sha256.Sum256(data[sha256.Size:])
	if !bytes.Equal(data[:sha256.Size], sum[:]) || json.Unmarshal(data[sha256.Size:], &plan) != nil || len(plan) == 0 || plan[0].Name != records {
		return interrupted
	}
	var names []string
	for _, p := range plan {
		name := p.Name
		if name != records && !(name == journal && !p.Had) && !(strings.HasPrefix(name, places+"/") && placeName.MatchString(strings.TrimPrefix(name, places+"/"))) {
			return interrupted
		}
		if covered(names, name) || slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, name+"/") }) || !safeParents(home, name) {
			return interrupted
		}
		names = append(names, name)
	}
	for i := len(plan) - 1; i >= 0; i-- {
		if err := plan[i].undo(home, active); err != nil {
			return interrupted
		}
	}
	stage, err := os.MkdirTemp(home, ".stage-*")
	if err != nil {
		return interrupted
	}
	defer os.RemoveAll(stage)
	if os.Rename(active, filepath.Join(stage, "done")) != nil {
		return interrupted
	}
	return nil
}

func (p part) undo(home, active string) error {
	live, old, fresh := filepath.Join(home, p.Name), filepath.Join(active, "old", p.Name), filepath.Join(active, "new", p.Name)
	saved, err := exists(old)
	if err != nil {
		return err
	}
	there, err := exists(live)
	if err != nil {
		return err
	}
	if saved && !p.Had {
		return interrupted
	}
	if p.Had && !saved {
		if !there {
			return interrupted
		}
		return nil
	}
	if there {
		if ok, err := exists(fresh); err != nil || ok {
			return interrupted
		}
		if err := move(live, fresh); err != nil {
			return err
		}
	}
	if saved {
		return move(old, live)
	}
	return nil
}

func unpack(to string, in io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, in)
	return errors.Join(err, f.Sync(), f.Close())
}
