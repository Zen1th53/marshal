package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Item is one file or folder.
type Item struct {
	Name, Path string
	Folder     bool
}

// List returns what lies in folder, folders first, without hidden names.
func List(folder string) ([]Item, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(folder, e.Name())
		info, err := os.Stat(path) // follows a link
		if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
			continue
		}
		items = append(items, Item{Name: e.Name(), Path: path, Folder: info.IsDir()})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Folder && !items[j].Folder })
	return items, nil
}

// allMost is how many files are listed in a whole project.
const allMost = 20000

// All returns the files below folder, named by their path from there, without
// hidden ones and those that others have made or brought. Of a very large project
// it returns the first ones.
func All(ctx context.Context, folder string) ([]Item, error) {
	var items []Item
	err := filepath.WalkDir(folder, func(path string, e fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case path == folder:
			return err
		case err != nil:
			return nil // one folder that cannot be read does not hide the others
		case strings.HasPrefix(e.Name(), ".") || e.IsDir() && brought[e.Name()]:
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case !e.Type().IsRegular():
			return nil
		case len(items) == allMost:
			return filepath.SkipAll
		}
		name, err := filepath.Rel(folder, path)
		if err == nil {
			items = append(items, Item{Name: filepath.ToSlash(name), Path: path})
		}
		return nil
	})
	return items, err
}

var brought = map[string]bool{"node_modules": true, "vendor": true, "__pycache__": true}

// Save writes a new file into folder and returns its path. It never takes the place of
// another one: when the name is there already, a number is put behind it.
func Save(folder, name string, from io.Reader) (string, error) {
	name = filepath.Base(filepath.Clean("/" + strings.ReplaceAll(name, ":", ".")))
	if name == string(filepath.Separator) {
		name = "marshal"
	}
	// Publish only complete exports. Linking never replaces an existing file,
	// even when another window chooses the same name during the copy.
	f, err := os.CreateTemp(folder, ".marshal-export-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = io.Copy(f, from); err == nil {
		err = f.Sync()
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return "", err
	}
	end := filepath.Ext(name)
	path := filepath.Join(folder, name)
	for n := 2; ; n++ {
		err := os.Link(f.Name(), path)
		if errors.Is(err, fs.ErrExist) && n < 1000 {
			path = filepath.Join(folder, strings.TrimSuffix(name, end)+" "+strconv.Itoa(n)+end)
			continue
		}
		if err != nil {
			return "", err
		}
		return path, nil
	}
}

// ErrLarge says that a file is larger than what was asked for.
var ErrLarge = errors.New("the file is too large")

// Read returns what is in a file of at most most bytes.
func Read(path string, most int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(content)) > most {
		return nil, ErrLarge
	}
	return content, err
}
