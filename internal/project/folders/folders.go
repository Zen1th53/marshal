package folders

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Inside is what a folder has in it.
type Inside struct {
	Folder  string   // absolute
	Up      string   // the folder around it; "" at the top
	Folders []string // absolute, by name; hidden ones and files are left out
}

// In looks into a folder; "" is the user's home folder. It looks only at the names, and
// not into the folders that it finds. An error is one sentence for the user.
func In(folder string) (Inside, error) {
	if folder == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Inside{}, errors.New("This user has no home folder.")
		}
		folder = home
	}
	folder, err := filepath.Abs(folder)
	if err != nil {
		return Inside{}, unusable(folder, err)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return Inside{}, unusable(folder, err)
	}
	in := Inside{Folder: folder}
	if up := filepath.Dir(folder); up != folder {
		in.Up = up
	}
	for _, e := range entries {
		path := filepath.Join(folder, e.Name())
		if !strings.HasPrefix(e.Name(), ".") && isFolder(path, e) {
			in.Folders = append(in.Folders, path)
		}
	}
	slices.SortStableFunc(in.Folders, func(a, b string) int {
		return strings.Compare(strings.ToLower(filepath.Base(a)), strings.ToLower(filepath.Base(b)))
	})
	return in, nil
}

// isFolder also takes a link that leads to a folder.
func isFolder(path string, e fs.DirEntry) bool {
	if e.Type()&fs.ModeSymlink == 0 {
		return e.IsDir()
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func unusable(folder string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("There is no folder %s.", folder)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("Marshal is not allowed to look into the folder %s.", folder)
	}
	return fmt.Errorf("The folder %s cannot be read.", folder)
}
