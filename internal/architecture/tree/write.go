package tree

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Card is the node.json of a folder.
type Card struct {
	Address  string    `json:"address"`
	Does     string    `json:"does"`
	Children []string  `json:"children"`
	Imports  *[]string `json:"imports,omitempty"` // only of the root and the top of a branch
}

func (c Card) text() string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	_ = e.Encode(c) // plain values only
	return b.String()
}

// CardName is the file name of a card.
const CardName = "node.json"

// Place is a folder of the tree with the card in it. Folder is relative to the
// project, Address to the root.
type Place struct {
	Folder, Address string
	Card            *Card // nil when it has none
}

const rules = `# Project tree

The root is %s. Every folder below it is a node with a card, node.json: its
address, one line on what it does, and the names of its children. The address is
the way from the root to the folder.

1. A folder uses only its own children. Nobody points sideways or up.
2. What two branches need is written in each of them. Nothing is shared.
3. Fix behavior where it lives. A new feature grows under the father that fits
   best, or as a new branch at the root.
4. Give every new folder a card and name it in the card of its father.
5. The card at the top of a branch lists the packages of others that the branch
   uses, in "imports". So does the card of the root.
6. An agent assigned to a branch may change its contents and the extra files named in the order.
   Ask for a connection if the parent needs edits outside that scope.
   Connect a new branch through its parent's card and the smallest call or registration.
`

func ruleText(root string) string {
	if root == "." {
		root = "this folder"
	}
	return fmt.Sprintf(rules, root)
}

type starter map[string]string

func (s starter) add(dir, language, address, does string) {
	name := strings.ReplaceAll(path.Base(address), "-", "_") // a folder may have a hyphen, a package may not
	first := address == ""
	line := "// Address: " + address
	if first {
		name, line = "main", "// Address:" // nothing after it, not even a space
	}
	put := func(file, text string) { s[path.Join(dir, file)] = text }
	switch strings.ToLower(language) {
	case "go":
		put("doc.go", "// "+does+"\n//\n"+line+"\npackage "+name+"\n")
		if first {
			put("main.go", "package main\n\nfunc main() {}\n")
		}
	case "python":
		put("__init__.py", "# "+does+"\n")
		if first {
			put("__main__.py", "def main():\n    pass\n\n\nif __name__ == \"__main__\":\n    main()\n")
		}
	case "javascript", "typescript", "vue", "svelte":
		ending := ".js"
		if strings.EqualFold(language, "typescript") {
			ending = ".ts"
		}
		if first {
			put("main"+ending, "// "+does+"\nexport {}\n")
		} else {
			put("index"+ending, "// "+does+"\nexport {}\n")
		}
	} // in another language the card is enough to begin with
}

// Root is the folder in which a new project's tree begins.
const Root = "src"

// Start writes the first tree of a plan into a folder without code, and returns the
// new files.
func Start(ctx context.Context, folder string, p Plan, check func(map[string]string) string) ([]string, error) {
	s := initial(p)
	if wrong := check(s); wrong != "" {
		return nil, errors.New(wrong)
	}
	return s.write(ctx, folder, Root)
}

func initial(p Plan) starter {
	s := starter{"TREE.md": ruleText(Root)}
	root := Card{Does: p.Does, Children: []string{}}
	s.add(Root, p.Language, "", p.Does)
	for _, b := range p.Branches {
		root.Children = append(root.Children, b.Name)
		dir := path.Join(Root, b.Name)
		s.add(dir, p.Language, b.Name, b.Does)
		imports := append([]string{}, b.Imports...)
		s[path.Join(dir, CardName)] = Card{Address: b.Name, Does: b.Does, Children: []string{}, Imports: &imports}.text()
	}
	s[path.Join(Root, CardName)] = root.text()
	if strings.EqualFold(p.Language, "go") {
		s["go.mod"] = "module project\n\ngo 1.22\n"
	}
	return s
}

// Crown gives the folders that are there already one root: a card that names them,
// and the rules. No file that was there is changed.
func Crown(ctx context.Context, folder, root, does string, children []string) ([]string, error) {
	s := starter{
		path.Join(root, CardName): Card{Does: does, Children: append([]string{}, children...)}.text(),
	}
	if _, err := os.Lstat(path.Join(folder, "TREE.md")); errors.Is(err, fs.ErrNotExist) {
		s["TREE.md"] = ruleText(root)
	} else if err != nil {
		return nil, err
	}
	return s.write(ctx, folder, "")
}

// Grow makes a new folder under a father. Fathers go from the direct one up to the
// root. The direct one names the child when it has a card, and the packages go into
// the card at the top of the branch. made are new files, changed the cards.
func Grow(ctx context.Context, folder string, fathers []Place, b Branch, language string) (made, changed []string, err error) {
	if len(fathers) == 0 || !oneLine(b.Does) {
		return nil, nil, errors.New("A new branch needs a father and one line on what it does.")
	}
	if plain := strings.ReplaceAll(b.Name, "-", "_"); !NameFits(plain) {
		return nil, nil, fmt.Errorf("A new branch cannot be named %s. A name has small letters, digits, _ and -, begins with a letter and is no word of a programming language.", b.Name)
	} else if plain != b.Name && strings.EqualFold(language, "python") {
		return nil, nil, fmt.Errorf("Python cannot import a folder named %s. Name the branch %s.", b.Name, plain)
	}
	father := fathers[0]
	dir, address := path.Join(father.Folder, b.Name), path.Join(father.Address, b.Name)
	mine := Card{Address: address, Does: b.Does, Children: []string{}}
	cards := map[string]Card{}
	if father.Card != nil {
		c := *father.Card
		if slices.Contains(c.Children, b.Name) {
			return nil, nil, fmt.Errorf("The card of %s names a child %s already.", father.Folder, b.Name)
		}
		c.Children = append(slices.Clone(c.Children), b.Name)
		cards[father.Folder] = c
	}
	top := -1 // the topmost card below the root
	for i, f := range fathers {
		if f.Card != nil && f.Address != "" {
			top = i
		}
	}
	if top < 0 {
		imports := append([]string{}, b.Imports...)
		mine.Imports = &imports
	} else if len(b.Imports) > 0 {
		f := fathers[top]
		c, ok := cards[f.Folder]
		if !ok {
			c = *f.Card
		}
		var list []string
		if c.Imports != nil {
			list = slices.Clone(*c.Imports)
		}
		for _, name := range b.Imports {
			if !slices.Contains(list, name) {
				list = append(list, name)
			}
		}
		c.Imports = &list
		cards[f.Folder] = c
	}
	s := starter{path.Join(dir, CardName): mine.text()}
	s.add(dir, language, address, b.Does)
	if made, err = s.write(ctx, folder, dir); err != nil {
		if errors.Is(err, fs.ErrExist) {
			err = fmt.Errorf("There is a folder %s already.", dir)
		}
		return nil, nil, err
	}
	at, err := os.OpenRoot(folder)
	if err != nil {
		return made, nil, err
	}
	defer at.Close()
	for _, where := range slices.Sorted(maps.Keys(cards)) {
		file := path.Join(where, CardName)
		if err := at.WriteFile(file, []byte(cards[where].text()), 0o644); err != nil {
			return made, changed, err
		}
		changed = append(changed, file)
	}
	return made, changed, nil
}

// Sentence is the first sentence of an order that says something. A card says what its
// branch does; what the worker is told besides that is for the worker alone.
func Sentence(order string) string {
	order = strings.TrimSpace(order)
	for at, r := range order {
		if !strings.ContainsRune(".!?", r) {
			continue
		}
		end := at + 1
		for _, closing := range []string{`"`, "'", ")", "”", "’", "»"} {
			if strings.HasPrefix(order[end:], closing) {
				end += len(closing)
				break
			}
		}
		rest := order[end:]
		next := strings.TrimLeftFunc(rest, unicode.IsSpace)
		if len(next) == len(rest) || !begins(next) || !tells(order[:end]) {
			continue
		}
		word := order[strings.LastIndexFunc(order[:at], unicode.IsSpace)+1 : at]
		if r == '.' && len(word) < 6 && strings.Contains(word, ".") {
			continue // short for something, such as e.g.
		}
		return order[:end]
	}
	return order
}

// begins reports whether a text starts like a sentence: with a capital, with something
// quoted, or with the name of a file or of something in the code.
func begins(text string) bool {
	first, _ := utf8.DecodeRuneInString(text)
	if unicode.IsLetter(first) && !unicode.IsLower(first) || strings.ContainsRune("`\"'“‘«([", first) {
		return true
	}
	word := strings.Fields(text)[0]
	if number := strings.TrimRight(word, ".)"); number != word && strings.Trim(number, "0123456789") == "" {
		return true // the next one of a list
	}
	word = strings.TrimRight(word, ".,:;!?")
	return unicode.IsLetter(first) && strings.ContainsAny(word, "/_.")
}

// tells reports whether a text has more than one word; a number or a greeting has not.
func tells(text string) bool {
	words := slices.DeleteFunc(strings.Fields(text), func(word string) bool { return !strings.ContainsFunc(word, unicode.IsLetter) })
	return len(words) > 1
}

// ReadCard reads a card whole. A field that is not known is an error, because
// writing the card again would lose it.
func ReadCard(data []byte) (*Card, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var c Card
	if err := d.Decode(&c); err != nil {
		return nil, err
	}
	return &c, nil
}

// write makes the files, and the folder head, which must be new. It never writes
// over a file, and takes everything back when one cannot be made.
func (s starter) write(ctx context.Context, folder, head string) (files []string, err error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var made []string
	defer func() {
		if err != nil {
			files = nil
			for _, name := range slices.Backward(made) {
				root.Remove(name)
			}
		}
	}()
	if head != "" {
		if err := root.Mkdir(head, 0o755); err != nil {
			return nil, err
		}
		made = append(made, head)
	}
	for _, name := range slices.Sorted(maps.Keys(s)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if dir := path.Dir(name); dir != "." && dir != head {
			if err := root.Mkdir(dir, 0o755); err == nil {
				made = append(made, dir)
			} else if !errors.Is(err, fs.ErrExist) {
				return nil, err
			}
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("There is a file %s already. Nothing was changed. (%w)", name, fs.ErrExist)
		}
		if err != nil {
			return nil, err
		}
		made = append(made, name)
		_, err = f.WriteString(s[name])
		if closed := f.Close(); err == nil {
			err = closed
		}
		if err != nil {
			return nil, err
		}
		files = append(files, name)
	}
	return files, nil
}
