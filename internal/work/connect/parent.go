package connect

import (
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"
)

func listsChild(data []byte, folder string) bool {
	var listing struct{ Children []string }
	return json.Unmarshal(data, &listing) == nil && slices.Contains(listing.Children, path.Base(folder))
}

// MissingEdit pairs the parent card with the source file. Never guess
// between unrelated entry files.
func MissingEdit(project, folder string, requests []string) (string, error) {
	if folder == "." || project == "" {
		return "", nil
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return "", err
	}
	defer root.Close()
	parent := path.Dir(folder)
	var card, call bool
	for _, request := range requests {
		name := File(request)
		if name == path.Join(parent, "node.json") {
			card = true
		} else if path.Dir(name) == parent && source(name) {
			if f, err := root.Lstat(name); err != nil || !f.Mode().IsRegular() {
				return "", os.ErrInvalid
			}
			call = true
		}
	}
	if card == call {
		return "", nil
	}
	if call {
		name := path.Join(parent, "node.json")
		data, err := root.ReadFile(name)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if listsChild(data, folder) {
			return "", nil
		}
		return request(name, "list "+path.Base(folder)+" as a child")
	}
	dir, err := root.Open(parent)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	files, err := dir.ReadDir(-1)
	if err != nil {
		return "", err
	}
	var candidates []string
	for _, f := range files {
		if f.Type().IsRegular() && source(f.Name()) {
			candidates = append(candidates, f.Name())
		}
	}
	if len(candidates) != 1 {
		return "", os.ErrInvalid
	}
	return request(path.Join(parent, candidates[0]), "add the smallest call or registration that uses "+path.Base(folder))
}

func request(file, edit string) (string, error) {
	if strings.ContainsAny(file, "\n\r\x60") {
		return "", os.ErrInvalid
	}
	if strings.Contains(file, " ") {
		file = "\x60" + file + "\x60"
	}
	return file + " " + edit, nil
}

func source(file string) bool {
	switch path.Ext(file) {
	case ".go":
		return !strings.HasSuffix(file, "_test.go")
	case ".js", ".ts", ".tsx", ".jsx", ".py", ".rs", ".java", ".c", ".cpp", ".rb", ".swift":
		return true
	}
	return false
}
