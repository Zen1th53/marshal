package functions

import (
	"errors"
	"path"
	"strings"

	"go.yaml.in/yaml/v3"
)

// File is where a project keeps its list.
const File = "docs/features.yaml"

// The states of a function. Any other word is Unknown.
const (
	Works   = "works"
	Partial = "partial"
	Stub    = "stub"
	Dead    = "dead"
	Unknown = "unknown"
)

// State returns one of the states.
func State(word string) string {
	switch word {
	case Works, Partial, Stub, Dead:
		return word
	}
	return Unknown
}

// Function is one entry of the list.
type Function struct{ ID, Name, State string }

// Read returns the functions by the part that they belong to, in their order: the
// part that the list names as "component", or the one that owns the first of the
// files or folders in "sources". "" is what belongs to no part.
func Read(data []byte, parts map[string]bool, owner map[string]string) (map[string][]Function, error) {
	var list struct {
		Features []struct {
			ID        string   `yaml:"id"`
			Name      string   `yaml:"name"`
			Status    string   `yaml:"status"`
			Component string   `yaml:"component"`
			Sources   []string `yaml:"sources"`
		} `yaml:"features"`
	}
	if yaml.Unmarshal(data, &list) != nil {
		return nil, errors.New("the list of functions in " + File + " cannot be read")
	}
	folders := map[string]string{} // to the part that owns all of it, or ""
	for file, part := range owner {
		for d := path.Dir(file); d != "."; d = path.Dir(d) {
			if known, ok := folders[d]; ok && known != part {
				part = ""
			}
			folders[d] = part
		}
	}
	out := map[string][]Function{}
	for _, f := range list.Features {
		part := f.Component
		if !parts[part] {
			part = ""
			for _, s := range f.Sources {
				s = strings.TrimSuffix(path.Clean(s), "/")
				if part = owner[s]; part == "" {
					part = folders[s]
				}
				if part != "" {
					break
				}
			}
		}
		if f.Name == "" {
			f.Name = f.ID
		}
		if f.Name != "" {
			out[part] = append(out[part], Function{ID: f.ID, Name: f.Name, State: State(f.Status)})
		}
	}
	return out, nil
}
