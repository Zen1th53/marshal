package files

import (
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
