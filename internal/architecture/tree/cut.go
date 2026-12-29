package tree

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// Cut takes a folder away that still holds exactly what Grow wrote into it, and its name out of the
// card of its father. gone are the files, changed the card. All are empty when anything else is in
// the folder. When something fails, everything is as it was.
func Cut(folder string, father Place, name string) (gone, changed []string, err error) {
	dir := path.Join(father.Folder, name)
	there := starter{}
	err = fs.WalkDir(os.DirFS(filepath.Join(folder, filepath.FromSlash(dir))), ".", func(file string, d fs.DirEntry, err error) error {
		if err != nil || file == "." {
			return err
		}
		if !d.Type().IsRegular() {
			return errMore
		}
		data, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(dir), file))
		there[path.Join(dir, file)] = string(data)
		return err
	})
	if errors.Is(err, errMore) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !there.untouched(dir, path.Join(father.Address, name)) {
		return nil, nil, nil
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	card, old := path.Join(father.Folder, CardName), []byte(nil)
	defer func() {
		if err == nil {
			return
		}
		_ = root.Mkdir(dir, 0o755) // it can be there still
		for _, file := range gone {
			_ = root.WriteFile(file, []byte(there[file]), 0o644)
		}
		if old != nil {
			_ = root.WriteFile(card, old, 0o644)
		}
		gone, changed = nil, nil
	}()
	if father.Card != nil && slices.Contains(father.Card.Children, name) {
		if old, err = root.ReadFile(card); err != nil {
			return nil, nil, err
		}
		c := *father.Card
		c.Children = slices.DeleteFunc(slices.Clone(c.Children), func(child string) bool { return child == name })
		if err = root.WriteFile(card, []byte(c.text()), 0o644); err != nil {
			return nil, nil, err
		}
		changed = []string{card}
	}
	for file := range there {
		if err = root.Remove(file); err != nil {
			return gone, changed, err
		}
		gone = append(gone, file)
	}
	slices.Sort(gone)
	err = root.Remove(dir)
	return gone, changed, err
}

var errMore = errors.New("there is more in it")

// untouched reports whether these are the files of a new branch in one of the languages.
func (s starter) untouched(dir, address string) bool {
	text := s[path.Join(dir, CardName)]
	card, err := ReadCard([]byte(text))
	if err != nil || card.Address != address || len(card.Children) > 0 || card.text() != text {
		return false
	}
	for _, language := range []string{"", "go", "python", "javascript", "typescript"} {
		made := starter{path.Join(dir, CardName): text}
		made.add(dir, language, address, card.Does)
		if len(made) == len(s) && !slices.ContainsFunc(made.names(), func(file string) bool { return made[file] != s[file] }) {
			return true
		}
	}
	return false
}

func (s starter) names() (all []string) {
	for name := range s {
		all = append(all, name)
	}
	return all
}
