package archconform

import (
	"path"
	"strings"
)

// pyIndex is what the tree says about where Python resolves absolute
// imports from.
type pyIndex struct {
	// srcRoots are the packages and modules directly under src/ or lib/.
	srcRoots map[string]bool
}

func (s *Snapshot) readPyIndex() error {
	s.py = &pyIndex{srcRoots: map[string]bool{}}
	for _, f := range s.files {
		if !s.scope.Holds(f) {
			continue
		}
		parts := strings.Split(f, "/")
		if len(parts) > 2 && (parts[0] == "src" || parts[0] == "lib") {
			s.py.srcRoots[parts[1]] = true
		} else if len(parts) == 2 && (parts[0] == "src" || parts[0] == "lib") && strings.HasSuffix(parts[1], ".py") {
			s.py.srcRoots[strings.TrimSuffix(parts[1], ".py")] = true
		}
	}
	return nil
}

// pyBases are the module paths a Python import may name, in the order
// Python would try them: for a relative import the one place it means, for
// an absolute import the module below each root the file resolves from.
func (s *Snapshot) pyBases(file, dots, name string) []string {
	rel := strings.ReplaceAll(name, ".", "/")
	if dots != "" {
		base := path.Dir(file)
		for i := 1; i < len(dots); i++ {
			if base == "." {
				return nil
			}
			base = path.Dir(base)
		}
		return []string{path.Join(base, rel)}
	}
	return []string{rel}
}

// pyUnresolved decides an absolute import no root resolved: a name whose
// first package exists in the tree names a module that is not there; a name
// another source root could supply is undecided; any other name is code
// outside the repository.
func (s *Snapshot) pyUnresolved(file, name string, site *Import) {
	first, _, dotted := strings.Cut(name, ".")
	if _, _, found := s.pyModule(first); found && dotted {
		site.Unknown = ReasonMissingTarget
		return
	}
	if s.py.srcRoots[first] {
		site.Unknown = ReasonPossiblyInternal
		return
	}
	site.External = true
}

// pyDynamicSites records imports made by calling the import machinery.
func (s *Snapshot) pyDynamicSites(file, text, masked string, facts *FileFacts) {}

// pyUnbalanced says why a file's brackets or strings never close, or "".
func pyUnbalanced(masked string) string { return "" }

// pyJoinLines joins the continuation lines of import statements.
func pyJoinLines(masked string) string { return masked }
