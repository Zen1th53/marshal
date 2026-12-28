package connect

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func listsChild(data []byte, folder string) bool {
	var listing struct{ Children []string }
	return json.Unmarshal(data, &listing) == nil && slices.Contains(listing.Children, path.Base(folder))
}

var childList = regexp.MustCompile(`"children"\s*:\s*\[[^\]]*\]`)

// NameChild puts the name of the branch into its parent's card where its address was written, such
// as "orders/tax" for "tax". Any other name stays as it is, for Check to refuse.
func NameChild(project, folder string) {
	root, err := os.OpenRoot(project)
	if err != nil {
		return
	}
	defer root.Close()
	name := path.Join(path.Dir(folder), "node.json")
	data, err := root.ReadFile(name)
	var listing struct{ Children []string }
	if err != nil || json.Unmarshal(data, &listing) != nil || slices.Contains(listing.Children, path.Base(folder)) {
		return
	}
	for _, child := range listing.Children {
		if !strings.HasSuffix("/"+folder, "/"+strings.TrimSuffix(strings.TrimPrefix(child, "./"), "/")) {
			continue
		}
		fixed := childList.ReplaceAllStringFunc(string(data), func(list string) string {
			return strings.Replace(list, strconv.Quote(child), strconv.Quote(path.Base(folder)), 1)
		})
		if listsChild([]byte(fixed), folder) {
			_ = root.WriteFile(name, []byte(fixed), 0o600) // else Check says what is wrong
		}
		return
	}
}

// cardAbove is the card that names this folder, empty for the project's own.
func cardAbove(folder string) string {
	if folder == "." {
		return ""
	}
	return path.Join(path.Dir(folder), "node.json")
}

// onlyAdds reports whether a card differs only in the name of one more child.
func onlyAdds(ctx context.Context, git Git, top, file, child, before, after string) bool {
	var cards [2]map[string]any
	var children [2][]string
	for i, commit := range []string{before, after} {
		text, _, code := git(ctx, top, "show", commit+":"+file)
		var listing struct{ Children []string }
		if code != 0 || json.Unmarshal([]byte(text), &cards[i]) != nil || json.Unmarshal([]byte(text), &listing) != nil {
			return false
		}
		delete(cards[i], "children")
		children[i] = listing.Children
	}
	want := append(slices.Clone(children[0]), child)
	slices.Sort(want)
	slices.Sort(children[1])
	return !slices.Contains(children[0], child) && slices.Equal(want, children[1]) && reflect.DeepEqual(cards[0], cards[1])
}

// Above tells the one who connects that a first card for the parent has to be named in the card
// above it. It is empty when there is no such card, or nothing to add to it.
func Above(project, folder string) string {
	root, err := os.OpenRoot(project)
	if err != nil {
		return ""
	}
	defer root.Close()
	parent := path.Dir(folder)
	if _, err := root.Lstat(path.Join(parent, "node.json")); parent == "." || !os.IsNotExist(err) {
		return ""
	}
	data, err := root.ReadFile(cardAbove(parent))
	if err != nil || listsChild(data, parent) {
		return ""
	}
	return "The card " + path.Join(parent, "node.json") + " will be the first one in that folder. Add " + strconv.Quote(path.Base(parent)) + " to children in " + cardAbove(parent) +
		" too and change nothing else there. That edit counts as requested."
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
	if InUse(project, folder) {
		return "", nil // only the card did not say so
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
// none. It is empty when they do, or when a file there uses the branch already.
func Choose(project, folder string, requests []string) string {
	if !choosesCaller(folder, requests) || InUse(project, folder) {
		return ""
	}
	where := path.Dir(folder) + "/"
	if where == "./" {
		where = "the project's top folder"
	}
	return "No file is named that uses the branch. Choose the one existing source file directly in " + where + " that should use " + path.Base(folder) +
		", and add the smallest call or registration there. That one file counts as named in the request."
}

// InUse reports whether a source file of the parent uses the branch already.
func InUse(project, folder string) bool {
	root, err := os.OpenRoot(project)
	if err != nil {
		return false
	}
	defer root.Close()
	files, err := fs.ReadDir(root.FS(), path.Dir(folder))
	if err != nil {
		return false
	}
	return slices.ContainsFunc(files, func(f fs.DirEntry) bool {
		if !f.Type().IsRegular() || !source(f.Name()) {
			return false
		}
		text, err := root.ReadFile(path.Join(path.Dir(folder), f.Name()))
		return err == nil && len(uses(f.Name(), string(text), folder)) > 0
	})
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
