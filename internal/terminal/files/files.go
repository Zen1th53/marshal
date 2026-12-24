package files

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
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
