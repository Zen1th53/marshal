package archconform

import (
	"path"
	"slices"
	"strings"
)

type pyIndex struct {
	dirs       map[string]bool   // directories containing Python source
	owners     map[string]string // nearest project owning a source directory
	projects   map[string]*pyProject
	exports    map[string]pyPackageExports
	candidates map[string]bool // top-level names available under a plausible search root
}

type pyProject struct {
	dir   string
	roots []pySearchRoot
}

type pySearchRoot struct {
	dir  string
	name string // only this top-level package or module, when specified
}

var pyMetadata = map[string]bool{"pyproject.toml": true, "setup.py": true, "setup.cfg": true}

func (s *Snapshot) readPyIndex() error {
	py := &pyIndex{dirs: map[string]bool{}, owners: map[string]string{}, projects: map[string]*pyProject{".": {dir: "."}}}
	s.py = py
	var configs, initializers []string
	for _, f := range s.files {
		if strings.HasSuffix(f, ".py") && s.modes[f] != modeSubmodule {
			for d := path.Dir(f); !py.dirs[d]; d = path.Dir(d) {
				py.dirs[d] = true
			}
			if path.Base(f) == "__init__.py" && s.scope.Holds(f) {
				initializers = append(initializers, f)
			}
		}
		if pyMetadata[path.Base(f)] && s.scope.Holds(f) {
			d := path.Dir(f)
			// A setup.py inside a Python package can be an ordinary module.
			if path.Base(f) == "setup.py" && s.pyIsPackage(d) {
				continue
			}
			if py.projects[d] == nil {
				py.projects[d] = &pyProject{dir: d}
			}
			configs = append(configs, f)
		}
	}
	for d := range py.dirs {
		py.owner(d)
	}
	for _, p := range py.projects {
		p.addRoot(py, ".", "")
		for _, layout := range []string{"src", "lib"} {
			if !s.pyIsPackage(path.Join(p.dir, layout)) {
				p.addRoot(py, layout, "")
			}
		}
	}
	if s.read == nil {
		s.pyIndexCandidates(nil)
		return nil
	}
	for start := 0; start < len(configs); start += ReadChunk {
		chunk := configs[start:min(start+ReadChunk, len(configs))]
		texts, err := s.readSources(chunk)
		if err != nil {
			return err
		}
		for _, f := range chunk {
			s.pyPackaging(path.Base(f), texts[f], py.projects[path.Dir(f)])
		}
	}
	s.pyIndexCandidates(nil)
	return s.pyReadPackageExports(initializers)
}

func (s *Snapshot) pyIndexCandidates(roots map[string]bool) {
	if roots == nil {
		roots = map[string]bool{}
	}
	names := map[string]bool{}
	for _, p := range s.py.projects {
		for _, r := range p.roots {
			if r.name == "" {
				roots[r.dir] = true
			} else {
				names[r.name] = true
			}
		}
	}
	for _, file := range s.files {
		if path.Ext(file) == ".py" {
			if _, local := s.pyContext(file); local != "" {
				roots[local] = true
			}
		}
	}
	for dir := range s.py.dirs {
		if dir != "." && roots[path.Dir(dir)] {
			names[path.Base(dir)] = true
		}
	}
	for _, file := range s.files {
		ext := path.Ext(file)
		if (ext == ".py" || ext == ".pyi") && roots[path.Dir(file)] {
			names[strings.TrimSuffix(path.Base(file), ext)] = true
		}
	}
	s.py.candidates = names
}

func (py *pyIndex) owner(dir string) string {
	if owner, ok := py.owners[dir]; ok {
		return owner
	}
	owner := dir
	if py.projects[dir] == nil {
		owner = py.owner(path.Dir(dir))
	}
	py.owners[dir] = owner
	return owner
}

func (p *pyProject) addRoot(py *pyIndex, rel, name string) {
	if path.IsAbs(rel) {
		return
	}
	rel = path.Clean(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return
	}
	dir := path.Join(p.dir, rel)
	if !py.dirs[dir] || py.owner(dir) != p.dir {
		return
	}
	r := pySearchRoot{dir: dir, name: name}
	for _, existing := range p.roots {
		if existing == r {
			return
		}
	}
	p.roots = append(p.roots, r)
}

func (s *Snapshot) pyIsPackage(dir string) bool {
	return s.isFile[path.Join(dir, "__init__.py")] && s.modes[path.Join(dir, "__init__.py")] == ""
}

// pyContext returns the project's roots and the importing file's top-level
// directory when it can act as a script/test root. A package or a source
// layout does not put each namespace subdirectory on sys.path.
func (s *Snapshot) pyContext(file string) (*pyProject, string) {
	p := s.py.projects[s.py.owners[path.Dir(file)]]
	if p == nil {
		p = s.py.projects["."]
	}
	rel := file
	if p.dir != "." {
		rel = strings.TrimPrefix(file, p.dir+"/")
	}
	first, _, nested := strings.Cut(rel, "/")
	if !nested {
		return p, ""
	}
	local := path.Join(p.dir, first)
	if s.pyIsPackage(local) {
		return p, ""
	}
	for _, root := range p.roots {
		if root.dir != p.dir && (root.dir == local || strings.HasPrefix(root.dir, local+"/")) {
			return p, ""
		}
	}
	return p, local
}

type pyModule struct {
	dirs     []string // the paths searched for children of a package
	target   string
	external bool
	unknown  string
}

func (m pyModule) site(line int, spec string) Import {
	site := Import{Line: line, Spec: spec, Target: m.target, External: m.external, Unknown: m.unknown}
	if m.target == "" && !m.external && m.unknown == "" {
		// PEP 420 namespaces are search paths and have no source file.
		site.Unknown = ReasonPythonNamespace
	}
	return site
}

func (s *Snapshot) pyFind(roots []string, name string, absolute bool) pyModule {
	var portions []string
	var match pyModule
	for _, root := range roots {
		p := path.Join(root, name)
		init, module := p+"/__init__.py", p+".py"
		switch {
		case s.pyIsPackage(p):
			if match.target != "" && match.target != init {
				return pyModule{unknown: ReasonPythonImportPath}
			}
			match = pyModule{target: init, dirs: []string{p}}
		case s.isFile[module] && s.modes[module] == "":
			if match.target != "" && match.target != module {
				return pyModule{unknown: ReasonPythonImportPath}
			}
			match = pyModule{target: module}
		case s.isFile[init] || s.isFile[module]:
			return pyModule{unknown: ReasonPythonImportPath}
		case s.py.dirs[p]:
			portions = append(portions, p)
		}
	}
	if match.target != "" {
		return match
	}
	// A directory without an initializer cannot shadow the standard library.
	if absolute && pyStdlib[name] {
		return pyModule{external: true}
	}
	if len(portions) > 0 {
		return pyModule{dirs: portions}
	}
	if absolute {
		if s.py.candidates[name] {
			return pyModule{unknown: ReasonPythonImportPath}
		}
		return pyModule{external: true}
	}
	return pyModule{unknown: ReasonMissingTarget}
}

func (s *Snapshot) pyWalk(m pyModule, name string) pyModule {
	for name != "" && m.unknown == "" && !m.external {
		if s.py.exports[m.target].pathOpaque {
			return pyModule{unknown: ReasonPythonImportPath}
		}
		var part string
		part, name, _ = strings.Cut(name, ".")
		m = s.pyFind(m.dirs, part, false)
	}
	return m
}

func (s *Snapshot) pyAbsolute(file, name string) pyModule {
	first, rest, _ := strings.Cut(name, ".")
	if pyBuiltin[first] {
		return pyModule{external: true}
	}
	p, local := s.pyContext(file)
	var storage [8]string
	roots := storage[:0]
	for _, r := range p.roots {
		if r.name != "" && r.name != first {
			continue
		}
		if !slices.Contains(roots, r.dir) {
			roots = append(roots, r.dir)
		}
	}
	if local != "" && !slices.Contains(roots, local) {
		roots = append(roots, local)
	}
	return s.pyWalk(s.pyFind(roots, first, true), rest)
}

func (s *Snapshot) pyRelative(file string, level int, name string) pyModule {
	dir := path.Dir(file)
	p, local := s.pyContext(file)
	root := p.dir
	if local != "" {
		root = local
	}
	for _, r := range p.roots {
		if len(r.dir) > len(root) && (dir == r.dir || strings.HasPrefix(dir, r.dir+"/")) {
			root = r.dir
		}
	}
	if dir == root {
		return pyModule{unknown: ReasonMissingTarget}
	}
	rel := dir
	if root != "." {
		rel = strings.TrimPrefix(dir, root+"/")
	}
	parts := strings.Split(rel, "/")
	if level > len(parts) {
		return pyModule{unknown: ReasonMissingTarget}
	}
	packageName := strings.Join(parts[:len(parts)-level+1], ".")
	if name != "" {
		packageName += "." + name
	}
	return s.pyWalk(pyModule{dirs: []string{root}}, packageName)
}

func (s *Snapshot) pyFromSites(file, dots, name string, imported []string, star bool, line int, facts *FileFacts) {
	m := pyModule{}
	if dots == "" {
		m = s.pyAbsolute(file, name)
	} else {
		m = s.pyRelative(file, len(dots), name)
	}
	s.pyFromModule(m, dots, name, imported, star, line, facts)
}

func (s *Snapshot) pyFromModule(m pyModule, dots, name string, imported []string, star bool, line int, facts *FileFacts) {
	var attributes []string
	for _, n := range imported {
		if len(m.dirs) == 0 {
			attributes = append(attributes, n)
			continue
		}
		child := s.pyWalk(m, n)
		if child.unknown == ReasonMissingTarget && m.target != "" {
			// The regular package is loaded even if the attribute is absent.
			attributes = append(attributes, n)
			continue
		}
		spec := dots + n
		if name != "" {
			spec = dots + name + "." + n
		}
		if m.target != "" && child.unknown == "" && s.pyMayExport(m.target, n) {
			child = pyModule{unknown: ReasonPythonPackageAttribute}
		}
		facts.Imports = append(facts.Imports, child.site(line, spec))
	}
	if len(attributes) > 0 || star || len(imported) == 0 {
		site := m.site(line, dots+name)
		site.Names = attributes
		facts.Imports = append(facts.Imports, site)
	}
}
