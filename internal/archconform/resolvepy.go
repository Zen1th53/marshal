package archconform

import (
	"path"
	"slices"
	"strings"
)

type pyIndex struct {
	dirs               map[string]bool   // directories containing Python source
	owners             map[string]string // nearest project owning a source directory
	projects           map[string]*pyProject
	exports            map[string]pyPackageExports
	candidates         map[string]bool     // top-level names available under a plausible search root
	potential          map[string][]string // tracked names that opaque metadata could expose, by owner
	testConfigs        map[string]pyTestConfig
	conftests          map[string]string // directory to pytest's import base
	sphinx             map[string][]pyPathChange
	hasOpaqueWorkspace bool
}

type pyProject struct {
	dir          string
	roots        []pySearchRoot
	declared     []pySearchRoot
	workspaces   []pyWorkspace
	dependencies []string
	installed    []pySearchRoot
	sharedTest   []string

	opaqueRoots        bool
	opaqueWorkspace    bool
	opaqueDependencies bool
	opaqueNames        map[string]bool
	linkedOpaque       []*pyProject
}

type pySearchRoot struct {
	dir  string
	name string // only this top-level package or module, when specified
}

var pyMetadata = map[string]bool{"pyproject.toml": true, "setup.py": true, "setup.cfg": true}

func (s *Snapshot) readPyIndex() error {
	py := &pyIndex{dirs: map[string]bool{}, owners: map[string]string{}, projects: map[string]*pyProject{".": {dir: "."}},
		testConfigs: map[string]pyTestConfig{}, conftests: map[string]string{}}
	s.py = py
	var configs, initializers, sphinx []string
	for _, f := range s.files {
		if strings.HasSuffix(f, ".py") && s.modes[f] != modeSubmodule {
			for d := path.Dir(f); !py.dirs[d]; d = path.Dir(d) {
				py.dirs[d] = true
			}
			if path.Base(f) == "__init__.py" && s.scope.Holds(f) {
				initializers = append(initializers, f)
			}
		}
		base := path.Base(f)
		if !s.scope.Holds(f) {
			continue
		}
		if base == "conftest.py" && s.modes[f] == "" {
			py.conftests[path.Dir(f)] = s.pyTestBase(f)
		}
		if base == "conf.py" {
			sphinx = append(sphinx, f)
		}
		if pyMetadata[base] || base == "hatch.toml" {
			d := path.Dir(f)
			// A setup.py inside a Python package can be an ordinary module.
			if base == "setup.py" && s.pyIsPackage(d) {
				continue
			}
			if py.projects[d] == nil {
				py.projects[d] = &pyProject{dir: d}
			}
			configs = append(configs, f)
		} else if base == "pytest.ini" || base == ".pytest.ini" || base == "tox.ini" {
			configs = append(configs, f)
		}
	}
	for d := range py.dirs {
		py.owner(d)
	}
	for _, p := range py.projects {
		p.addRoot(py, ".", "", false)
		for _, layout := range []string{"src", "lib"} {
			if !s.pyIsPackage(path.Join(p.dir, layout)) {
				p.addRoot(py, layout, "", false)
			}
		}
	}
	if s.read == nil {
		s.pyIndexCandidates()
		return nil
	}
	for start := 0; start < len(configs); start += ReadChunk {
		chunk := configs[start:min(start+ReadChunk, len(configs))]
		texts, err := s.readSources(chunk)
		if err != nil {
			return err
		}
		for _, f := range chunk {
			if text, ok := texts[f]; ok {
				s.pyPackaging(f, text)
			} else {
				s.pyUnreadMetadata(f)
			}
		}
	}
	s.pyLinkProjects()
	if err := s.pyReadSphinx(sphinx); err != nil {
		return err
	}
	s.pyIndexCandidates()
	return s.pyReadPackageExports(initializers)
}

func (s *Snapshot) pyIndexCandidates() {
	roots := map[string]bool{}
	names := map[string]bool{}
	potential := map[string][]string{}
	for _, cfg := range s.py.testConfigs {
		for _, dir := range cfg.paths {
			roots[dir] = true
		}
	}
	for _, dir := range s.py.conftests {
		roots[dir] = true
	}
	for _, changes := range s.py.sphinx {
		for _, change := range changes {
			if !change.opaque {
				roots[change.dir] = true
			}
		}
	}
	for _, p := range s.py.projects {
		for name := range p.opaqueNames {
			potential[name] = append(potential[name], p.dir)
		}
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
			p, local := s.pyContext(file)
			if local != "" {
				roots[local] = true
			}
			if pyIsTest(file) {
				_, bases, _ := s.pyTestContext(file, p)
				for _, base := range bases {
					roots[base] = true
				}
			}
		}
	}
	for dir := range s.py.dirs {
		if dir != "." {
			name := path.Base(dir)
			potential[name] = append(potential[name], s.py.owners[dir])
			if roots[path.Dir(dir)] {
				names[name] = true
			}
		}
	}
	for _, file := range s.files {
		ext := path.Ext(file)
		if (ext == ".py" || ext == ".pyi") && s.modes[file] != modeSubmodule {
			dir, name := path.Dir(file), strings.TrimSuffix(path.Base(file), ext)
			potential[name] = append(potential[name], s.py.owner(dir))
			if roots[dir] {
				names[name] = true
			}
		}
		if path.Base(file) == "__init__.pyi" && roots[path.Dir(path.Dir(file))] {
			names[path.Base(path.Dir(file))] = true
		}
	}
	s.py.candidates, s.py.potential = names, potential
}

func (py *pyIndex) owner(dir string) string {
	ancestor := dir
	var owner string
	for {
		if cached, ok := py.owners[ancestor]; ok {
			owner = cached
			break
		}
		if py.projects[ancestor] != nil {
			owner = ancestor
			break
		}
		ancestor = path.Dir(ancestor)
	}
	py.owners[ancestor] = owner
	for d := dir; d != ancestor; d = path.Dir(d) {
		py.owners[d] = owner
	}
	return owner
}

func (p *pyProject) addRoot(py *pyIndex, rel, name string, declared bool) {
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
	if declared && !slices.Contains(p.declared, r) {
		p.declared = append(p.declared, r)
	}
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

func (s *Snapshot) pyFind(roots []string, name string, ordered int) pyModule {
	var portions []string
	var match pyModule
	for i, root := range roots {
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
		if i < ordered && match.target != "" {
			return match
		}
	}
	if match.target == "" {
		match.dirs = portions
	}
	return match
}

func (s *Snapshot) pyWalk(m pyModule, name string) pyModule {
	for name != "" && m.unknown == "" && !m.external {
		if s.py.exports[m.target].pathOpaque {
			return pyModule{unknown: ReasonPythonImportPath}
		}
		var part string
		part, name, _ = strings.Cut(name, ".")
		m = s.pyFind(m.dirs, part, 0)
		if m.target == "" && len(m.dirs) == 0 && m.unknown == "" {
			return pyModule{unknown: ReasonMissingTarget}
		}
	}
	return m
}

func (s *Snapshot) pyAbsolute(file, name string, changes []pyPathChange, line int) pyModule {
	first, rest, _ := strings.Cut(name, ".")
	if pyBuiltin[first] {
		return pyModule{external: true}
	}
	p, local := s.pyContext(file)
	cfg, testBases, test := s.pyTestContext(file, p)
	sphinx, inherited := s.pySphinxPaths(file, p)
	var storage [8]string
	roots := storage[:0]
	add := func(dir string) {
		if !slices.Contains(roots, dir) {
			roots = append(roots, dir)
		}
	}
	var after []string
	opaquePrepend, opaqueAppend := -1, false
	if len(sphinx) > 0 && !inherited {
		changes = nil // the indexed conf.py includes paths relative to its cwd
	}
	for i, group := range [][]pyPathChange{sphinx, changes} {
		for _, change := range group {
			if change.line >= line && !(i == 0 && inherited) {
				continue
			}
			switch {
			case change.opaque && change.prepend:
				opaquePrepend = 0
			case change.opaque:
				opaqueAppend = true
			case change.prepend:
				roots = slices.Insert(roots, 0, change.dir)
				if opaquePrepend >= 0 {
					opaquePrepend++
				}
			default:
				after = append(after, change.dir)
			}
		}
	}
	if cfg.mode == "prepend" {
		for _, dir := range testBases {
			if !slices.Contains(cfg.paths, dir) {
				add(dir)
			}
		}
	}
	for _, dir := range cfg.paths {
		add(dir)
	}
	ordered := len(roots)
	for _, group := range [][]pySearchRoot{p.roots, p.installed} {
		for _, r := range group {
			if r.name == "" || r.name == first {
				add(r.dir)
			}
		}
	}
	if local != "" && (!test || cfg.mode == "") {
		add(local)
	}
	if cfg.mode == "append" {
		after = append(after, testBases...)
	}
	m := s.pyFind(roots, first, ordered)
	if len(s.py.potential[first]) != 0 {
		if opaquePrepend >= 0 && s.pyFind(roots[:opaquePrepend], first, opaquePrepend).target == "" ||
			opaqueAppend && m.target == "" && !pyStdlib[first] {
			return pyModule{unknown: ReasonPythonImportPath}
		}
	}
	if m.unknown == "" && s.py.metadataMayExpose(p, cfg, first) {
		// An earlier literal runner path can settle the lookup before
		// packaging paths participate. Unknown pytest options can change
		// the ordered paths themselves.
		if cfg.opaque || ordered == 0 || s.pyFind(roots[:ordered], first, ordered).target == "" {
			return pyModule{unknown: ReasonPythonImportPath}
		}
	}
	if m.target == "" && m.unknown == "" {
		// A namespace portion without an initializer cannot shadow the
		// standard library, which precedes appended paths.
		if pyStdlib[first] {
			return pyModule{external: true}
		}
		for _, dir := range append(after, p.sharedTest...) {
			if slices.Contains(roots, dir) {
				continue
			}
			extra := s.pyFind([]string{dir}, first, 1)
			if extra.target != "" || extra.unknown != "" {
				m = extra
				break
			}
			if len(extra.dirs) != 0 {
				m = pyModule{dirs: append(m.dirs, extra.dirs...)}
			}
		}
	}
	if m.target == "" && len(m.dirs) == 0 && m.unknown == "" {
		if s.py.candidates[first] {
			return pyModule{unknown: ReasonPythonImportPath}
		}
		return pyModule{external: true}
	}
	return s.pyWalk(m, rest)
}

func (s *Snapshot) pyRelative(file string, level int, name string) pyModule {
	p, _ := s.pyContext(file)
	if level > 1 && p.opaqueRoots {
		return pyModule{unknown: ReasonPythonImportPath}
	}
	root := s.pyPackageRoot(file)
	dir := path.Dir(file)
	if dir == root {
		return pyModule{unknown: ReasonMissingTarget}
	}
	rel := strings.TrimPrefix(dir, root+"/")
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

func (s *Snapshot) pyPackageRoot(file string) string {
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
	return root
}

func (s *Snapshot) pyFromSites(file, dots, name string, imported []string, star bool, changes []pyPathChange, line int, facts *FileFacts) {
	m := pyModule{}
	if dots == "" {
		m = s.pyAbsolute(file, name, changes, line)
	} else {
		m = s.pyRelative(file, len(dots), name)
	}
	s.pyFromModule(file, m, dots, name, imported, star, line, facts)
}

func (s *Snapshot) pyFromModule(file string, m pyModule, dots, name string, imported []string, star bool, line int, facts *FileFacts) {
	var attributes []string
	for _, n := range imported {
		if len(m.dirs) == 0 {
			attributes = append(attributes, n)
			continue
		}
		if s.pyBoundAttribute(file, m.target, n, line, dots != "") {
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
		if m.target != "" && child.unknown == "" && s.pyMayShadowChild(file, m.target, n, line) {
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
