package archconform

import (
	"path"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// StateDir is Marshal's own folder in a project. Nothing in it is ever part
// of the project's architecture.
const StateDir = ".marshal"

// Scope decides which files of one tree are held to the rules. It is the one
// place that decides scope for the submit coverage rule, the whole-tree
// check, the gates and the Web code view.
//
// The exact scope leaves a file out only on evidence, and names the rule:
// Git's own folder, Marshal's state folder, node_modules, __pycache__, and a
// vendor directory that holds a modules.txt (a Go vendor tree). Build,
// distribution, third-party and fixture directories and directories whose
// name starts with "." are in scope: they hold code people write.
//
// The legacy scope is the rule architectures accepted before the compiled
// mark were checked under: a fixed list of directory names and every
// dot-directory are left out.
type Scope struct {
	legacy bool
	// vendored are the vendor directories proven to be Go vendor trees.
	vendored map[string]bool
	// exists answers for a tree that is read as it is walked (the Web code
	// view), where no file list is at hand.
	exists func(path string) bool
}

// ProbeScope is the exact scope of a tree that is read lazily: exists
// reports whether a path is a file of the tree.
func ProbeScope(exists func(path string) bool) Scope { return Scope{exists: exists} }

// LegacyScope is the scope of a contract accepted without the compiled mark.
func LegacyScope() Scope { return Scope{legacy: true} }

// NewScope is the exact scope of a tree, from the tree's own files.
func NewScope(files []string) Scope {
	return newScope(files, nil)
}

func newScope(files []string, vendorMarkerAvailable func(string) bool) Scope {
	s := Scope{vendored: map[string]bool{}}
	for _, f := range files {
		if isGoVendorMarker(f) && (vendorMarkerAvailable == nil || vendorMarkerAvailable(f)) {
			s.vendored[path.Dir(clean(f))] = true
		}
	}
	return s
}

func isGoVendorMarker(file string) bool {
	file = clean(file)
	return path.Base(file) == "modules.txt" && path.Base(path.Dir(file)) == "vendor"
}

// ScopeOf is the scope a contract is checked under: exact for a compiled
// contract, legacy for any other.
func ScopeOf(c projectcontext.Contract, files []string) Scope {
	if c.Compiled == nil {
		return LegacyScope()
	}
	return NewScope(files)
}

// Legacy reports whether this is the legacy scope.
func (s Scope) Legacy() bool { return s.legacy }

// Excluded names the rule that leaves a path out of scope, or "" when no
// rule does. Only directories above the file decide it.
func (s Scope) Excluded(p string) string {
	p = clean(p)
	for start := 0; start < len(p); {
		width := strings.IndexByte(p[start:], '/')
		if width < 0 {
			break
		}
		end := start + width
		d := p[start:end]
		if s.legacy {
			if strings.HasPrefix(d, ".") {
				return "a directory whose name starts with \".\""
			}
			if SkippedDir(d) {
				return "directory " + d
			}
		} else {
			switch d {
			case ".git":
				return "Git's own folder"
			case StateDir:
				if start == 0 {
					return "Marshal's state folder"
				}
			case "node_modules":
				return "node_modules (installed packages)"
			case "__pycache__":
				return "__pycache__ (Python bytecode)"
			case "vendor":
				at := p[:end]
				if s.vendored[at] || s.exists != nil && s.exists(at+"/modules.txt") {
					return "a Go vendor tree (" + at + "/modules.txt)"
				}
			}
		}
		start = end + 1
	}
	return ""
}

// SkipsDir reports whether no file below a directory can be in scope, so a
// walk need not enter it.
func (s Scope) SkipsDir(dir string) bool { return s.Excluded(path.Join(dir, "x")) != "" }

// ListingExcludes are directory patterns, in Git's exclude syntax, that a
// listing of untracked files may leave out because the scope holds nothing
// in them.
func (s Scope) ListingExcludes() []string {
	if !s.legacy {
		return []string{"node_modules/", "__pycache__/"}
	}
	out := []string{".*/"}
	for _, d := range SkippedDirs {
		out = append(out, d+"/")
	}
	return out
}

// Holds reports whether no rule leaves the path out.
func (s Scope) Holds(p string) bool { return s.Excluded(p) == "" }

// InScope reports whether a path is source code held to the ownership rule:
// every such file must belong to exactly one part.
func (s Scope) InScope(p string) bool {
	if language, _ := Language(p); language == "" {
		return false
	}
	return s.Holds(p)
}
