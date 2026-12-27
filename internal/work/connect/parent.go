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

// MissingEdit pairs the parent card with the source file. Among several files it
// names none; the one who connects chooses then, see Choose. An error means that no
// file in the parent can use the branch.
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
	if len(candidates) == 0 {
		return "", os.ErrInvalid
	}
	if len(candidates) > 1 {
		return "", nil
	}
	return request(path.Join(parent, candidates[0]), "add the smallest call or registration that uses "+path.Base(folder))
}

// Missing reports whether a request names a source file that the project does not have.
func Missing(project, request string) bool {
	name := File(request)
	if project == "" || !source(name) {
		return false
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return false
	}
	defer root.Close()
	f, err := root.Lstat(name)
	return err != nil || !f.Mode().IsRegular()
}

// CardEdit is the request to list the branch in its parent's card, empty when the card
// lists it already or cannot be read.
func CardEdit(project, folder string) string {
	root, err := os.OpenRoot(project)
	if err != nil {
		return ""
	}
	defer root.Close()
	name := path.Join(path.Dir(folder), "node.json")
	data, err := root.ReadFile(name)
	if err != nil && !os.IsNotExist(err) || listsChild(data, folder) {
		return ""
	}
	edit, _ := request(name, "list "+path.Base(folder)+" as a child")
	return edit
}

// choosesCaller reports whether the requests name the parent card and no source file beside it.
func choosesCaller(folder string, requests []string) bool {
	parent, card := path.Dir(folder), false
	for _, request := range requests {
		name := File(request)
		if path.Dir(name) == parent && source(name) {
			return false
		}
		card = card || name == path.Join(parent, "node.json")
	}
	return card
}

// Choose tells the one who connects to find the calling file, when the requests name
// none. It is empty when they do.
func Choose(folder string, requests []string) string {
	if !choosesCaller(folder, requests) {
		return ""
	}
	where := path.Dir(folder) + "/"
	if where == "./" {
		where = "the project's top folder"
	}
	return "No file is named that uses the branch. Choose the one existing source file directly in " + where + " that should use " + path.Base(folder) +
		", and add the smallest call or registration there. That one file counts as named in the request."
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
