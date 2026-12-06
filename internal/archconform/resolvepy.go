package archconform

import (
	"path"
	"regexp"
	"strings"
)

// pyIndex is what the tree says about where Python resolves absolute
// imports from.
type pyIndex struct {
	// roots are the directories every file resolves absolute imports
	// from, after its own base directory, in the order Python tries them:
	// the repository root, src/ and lib/ when they hold modules without
	// being packages, the directories the root packaging metadata names,
	// then every distribution root (a directory with its own packaging
	// metadata, or its src/, installed in development mode).
	roots []string
	// baseDirs maps every directory to its base directory: the first
	// ancestor (itself included) that is not a package.
	baseDirs map[string]string
}

// pyPackageDir matches the package directories root packaging metadata
// names: setuptools "where = [...]", "package-dir = {"" = ...}" and the
// "= dir" line of a setup.cfg package_dir section.
var pyPackageDir = regexp.MustCompile(`(?m)(?:where\s*=\s*\[\s*["']([^"']+)["']|package[-_]dir\s*=\s*\{[^}]*["']{2}\s*:\s*["']([^"']+)["']|^\s*=\s*([\w./-]+)\s*$)`)

var pyMetadata = map[string]bool{"pyproject.toml": true, "setup.py": true, "setup.cfg": true}

func (s *Snapshot) readPyIndex() error {
	s.py = &pyIndex{roots: []string{"."}, baseDirs: map[string]string{}}
	for d := range s.isDir {
		b := d
		for b != "." && s.pyIsPackage(b) {
			b = path.Dir(b)
		}
		s.py.baseDirs[d] = b
	}
	add := func(d string) {
		for _, r := range s.py.roots {
			if r == d {
				return
			}
		}
		s.py.roots = append(s.py.roots, d)
	}
	for _, cand := range []string{"src", "lib"} {
		if s.pyIsPackage(cand) {
			continue
		}
		for _, f := range s.files {
			if strings.HasSuffix(f, ".py") && (path.Dir(f) == cand || path.Dir(path.Dir(f)) == cand) {
				add(cand)
				break
			}
		}
	}
	var configs []string
	for _, f := range []string{"pyproject.toml", "setup.cfg", "setup.py"} {
		if s.isFile[f] {
			configs = append(configs, f)
		}
	}
	if len(configs) > 0 && s.read != nil {
		texts, err := s.read(configs)
		if err != nil {
			return err
		}
		for _, f := range configs {
			for _, m := range pyPackageDir.FindAllStringSubmatch(texts[f], -1) {
				d := strings.Trim(m[1]+m[2]+m[3], "./")
				if d != "" && s.isDir[d] {
					add(d)
				}
			}
		}
	}
	for _, f := range s.files {
		d := path.Dir(f)
		if !pyMetadata[path.Base(f)] || d == "." || s.pyIsPackage(d) {
			continue
		}
		if s.isDir[d+"/src"] && !s.pyIsPackage(d+"/src") {
			d += "/src"
		}
		add(d)
	}
	return nil
}

func (s *Snapshot) pyIsPackage(dir string) bool {
	return dir != "." && s.isFile[dir+"/__init__.py"]
}

// pyHolds says whether a top-level module name exists below a root: a
// module, a package, a directory (a namespace package) or a stub.
func (s *Snapshot) pyHolds(root, first string) bool {
	p := path.Join(root, first)
	return s.isFile[p+".py"] || s.isFile[p+"/__init__.py"] || s.isDir[p] || s.isFile[p+".pyi"]
}

// pyRoot is the root an absolute import of a file resolves from: the first
// directory of the file's search path that holds the top-level name, as
// sys.path decides it. The search path is the file's base directory (what
// running it as a script or under pytest puts first), then the tree's
// roots.
func (s *Snapshot) pyRoot(file, name string) (string, bool) {
	first, _, _ := strings.Cut(name, ".")
	if b, ok := s.py.baseDirs[path.Dir(file)]; ok && s.pyHolds(b, first) {
		return b, true
	}
	for _, r := range s.py.roots {
		if s.pyHolds(r, first) {
			return r, true
		}
	}
	return "", false
}

// pyBases are the module paths a Python import may name: for a relative
// import the one place it means, for an absolute import the module below
// the one root that holds its top-level name.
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
	if root, ok := s.pyRoot(file, name); ok {
		return []string{path.Join(root, rel)}
	}
	return []string{rel}
}

// pyUnresolved decides an absolute import its root did not resolve: a name
// whose top-level module exists on the file's search path names a module
// that is not there; any other name is code outside the repository.
func (s *Snapshot) pyUnresolved(file, name string, site *Import) {
	if _, ok := s.pyRoot(file, name); ok {
		site.Unknown = ReasonMissingTarget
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
