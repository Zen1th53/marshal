package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Earlier versions brought a copy back in a folder with this beginning, without a
// saved plan: "new" held what was unpacked, "old" what it had taken the place of. One
// that was cut off left the folder.
const unplanned = ".restore-"

// aside begins the name of the folder with what such a restore had replaced.
const aside = "aside-"

var unclear = errors.New("An older restore was interrupted and needs recovery before this project can open.")

// Unplanned reports whether such a folder is there.
func Unplanned(home string) (bool, error) {
	left, err := beginning(home, unplanned)
	return len(left) > 0, err
}

// FinishUnplanned puts back what was moved away and not replaced yet. What had been
// replaced stays, because nothing says whether the restore had ended; the former data
// is then kept aside. tell is called when any data was concerned. It is refused while
// the records are missing and it is not clear why. It may be cut off and begun again.
func FinishUnplanned(home string, tell func()) error {
	left, err := beginning(home, unplanned)
	if err != nil {
		return err
	}
	for _, name := range left {
		work := filepath.Join(home, name)
		moved, err := putBack(home, work, records)
		if err != nil {
			return unclear
		}
		there, errThere := exists(filepath.Join(home, records))
		saved, errSaved := exists(filepath.Join(work, "old", records))
		if errThere != nil || errSaved != nil || saved && !there {
			return unclear
		}
		also, err := putBack(home, work, places)
		if err != nil {
			return unclear
		}
		former, err := holdsFile(filepath.Join(work, "old"))
		if err != nil {
			return unclear
		}
		if moved || also || former {
			tell()
		}
		if former {
			err = os.Rename(work, filepath.Join(home, aside+strings.TrimPrefix(name, unplanned)))
		} else {
			err = os.RemoveAll(work)
		}
		if err != nil {
			return unclear
		}
	}
	return nil
}

// putBack looks at name and, among the places, below it; the records are one whole.
// Only what still waits in "new" was cut off between its two moves; without that, the
// copy had nothing for this place.
func putBack(home, work, name string) (moved bool, err error) {
	live, old, fresh := filepath.Join(home, name), filepath.Join(work, "old", name), filepath.Join(work, "new", name)
	for _, file := range []string{old, fresh} {
		if ok, err := exists(file); err != nil || !ok {
			return false, err
		}
	}
	there, err := exists(live)
	if err != nil {
		return false, err
	}
	if !there {
		return true, move(old, live)
	}
	if name == records {
		return false, nil // newer ones, saved after the cut
	}
	info, err := os.Lstat(old)
	if err != nil || !info.IsDir() {
		return false, err
	}
	entries, err := os.ReadDir(old)
	for _, e := range entries {
		one, bad := putBack(home, work, filepath.Join(name, e.Name()))
		moved, err = moved || one, errors.Join(err, bad)
	}
	return moved, err
}

func holdsFile(dir string) (found bool, err error) {
	err = filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			found = true
			return fs.SkipAll
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return found, err
}

// ClearStages removes what a restore unpacked and could not remove. Only whoever holds
// the project may call it: a restore that runs needs its folder.
func ClearStages(home string) {
	left, _ := beginning(home, ".stage-")
	for _, name := range left {
		_ = os.RemoveAll(filepath.Join(home, name)) // tried again at the next start
	}
}

func beginning(home, with string) (names []string, err error) {
	entries, err := os.ReadDir(home)
	if err != nil {
		return nil, errors.New("Marshal could not check for an interrupted restore.")
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), with) {
			names = append(names, e.Name())
		}
	}
	return names, nil
}
