package archconform

import (
	"path"
	"strings"
)

func (s *Snapshot) pyPackaging(file, text string) {
	dir, base := path.Dir(file), path.Base(file)
	p := s.py.projects[dir]
	add := func(dir string) { p.addRoot(s.py, dir, "", true) }
	switch base {
	case "pytest.ini", ".pytest.ini", "tox.ini":
		s.pyReadTestINI(dir, base, text)
		return
	case "setup.cfg":
		s.pyReadTestINI(dir, base, text)
		for _, dir := range pySetupCfgRoots(text) {
			add(dir)
		}
		return
	case "setup.py":
		local := path.Join(p.dir, "setuptools")
		if s.isFile[local+".py"] || s.pyIsPackage(local) {
			return
		}
		dir, found, opaque := pySetupScriptRoot(text)
		if found {
			add(dir)
		}
		p.opaqueRoots = p.opaqueRoots || opaque
		return
	}
	root, ok := pyParseTOML(text)
	if !ok {
		s.pyUnreadMetadata(file)
		return
	}
	if base == "hatch.toml" {
		p.readHatchWorkspace(root.lookup("envs"))
		s.pyReadHatchPaths(p, root.lookup("build"))
		s.pyReadHatchPaths(p, root.lookup("build", "targets", "wheel"))
		return
	}
	if options := root.lookup("tool", "pytest", "ini_options"); options != nil {
		view := pyTOMLView{raw: options}
		opts := pyTestOptions{
			Pythonpath:  view.get("pythonpath"),
			Addopts:     view.get("addopts"),
			PythonFiles: view.get("python_files"),
			Testpaths:   view.get("testpaths"),
		}
		s.pyAddTestConfig(dir, opts, 2, view.opaque)
	}
	p.readWorkspace(root.lookup("tool", "uv", "workspace"))
	p.readWorkspace(root.lookup("tool", "pdm", "workspace"))
	p.readHatchWorkspace(root.lookup("tool", "hatch", "envs"))
	p.readDependencies(root)
	s.pyReadSetuptools(p, root.lookup("tool", "setuptools"))
	s.pyReadPoetryPackages(p, root.lookup("tool", "poetry"))
	for _, keys := range [][]string{{"tool", "hatch", "build"}, {"tool", "hatch", "build", "targets", "wheel"}} {
		s.pyReadHatchPaths(p, root.lookup(keys...))
	}
	pdm := pyTOMLView{raw: root.lookup("tool", "pdm", "build")}
	if dir := pdm.string("package-dir"); dir != "" {
		add(dir)
	}
	p.opaqueRoots = p.opaqueRoots || pdm.opaque
}

func (s *Snapshot) pyUnreadMetadata(file string) {
	dir := path.Dir(file)
	p := s.py.projects[dir]
	switch path.Base(file) {
	case "hatch.toml":
		p.opaqueRoots, p.opaqueWorkspace = true, true
	case "pyproject.toml":
		p.opaqueRoots, p.opaqueDependencies, p.opaqueWorkspace = true, true, true
		s.pyAddTestConfig(dir, pyTestOptions{}, 2, true)
	case "setup.py", "setup.cfg":
		p.opaqueRoots = true
	case "pytest.ini", ".pytest.ini":
		s.pyAddTestConfig(dir, pyTestOptions{}, 3, true)
	case "tox.ini":
		s.pyAddTestConfig(dir, pyTestOptions{}, 1, true)
	}
}

func (s *Snapshot) pyReadSetuptools(p *pyProject, raw any) {
	view := pyTOMLView{raw: raw}
	dirs := view.table("package-dir")
	for name, entry := range dirs {
		dir, ok := entry.(string)
		if name == "" {
			if ok {
				p.addRoot(s.py, dir, "", true)
			} else {
				view.opaque = true
			}
			continue
		}
		// The normal search model can express a mapping whose package
		// keeps its directory name. Renames require a finder mapping.
		if ok && pyIdent.MatchString(name) && path.Base(dir) == name && !path.IsAbs(dir) {
			s.pySelectedRoot(p, path.Dir(dir), name)
		} else {
			first, _, _ := strings.Cut(name, ".")
			p.addOpaqueName(first)
		}
	}
	switch packages := view.get("packages").(type) {
	case nil:
	case []any:
		// Explicit package names do not declare an additional root.
		_, ok := pyTOMLStrings(packages)
		view.opaque = view.opaque || !ok
	case *pyTOMLTable:
		find := pyTOMLView{raw: packages.lookup("find")}
		for _, dir := range find.strings("where") {
			p.addRoot(s.py, dir, "", true)
		}
		view.opaque = view.opaque || find.opaque
	default:
		view.opaque = true
	}
	p.opaqueRoots = p.opaqueRoots || view.opaque
}

func (s *Snapshot) pyReadPoetryPackages(p *pyProject, raw any) {
	view := pyTOMLView{raw: raw}
	for _, item := range view.array("packages") {
		entry := pyTOMLView{raw: item}
		include, from, to := entry.string("include"), entry.string("from"), entry.string("to")
		name := strings.TrimSuffix(include, ".py")
		if !entry.opaque && to == "" && pyIdent.MatchString(name) {
			s.pySelectedRoot(p, from, include)
		} else if pyIdent.MatchString(name) && to == "" {
			p.addOpaqueName(name)
		} else {
			// A glob or relocated package does not establish a literal
			// search root in this model.
			if first, _, _ := strings.Cut(to, "/"); pyIdent.MatchString(first) {
				p.addOpaqueName(first)
			}
			view.opaque = true
		}
	}
	p.opaqueRoots = p.opaqueRoots || view.opaque
}

func (s *Snapshot) pyReadHatchPaths(p *pyProject, raw any) {
	view := pyTOMLView{raw: raw}
	for _, pkg := range view.strings("packages") {
		s.pySelectedRoot(p, path.Dir(pkg), path.Base(pkg))
	}
	switch sources := view.get("sources").(type) {
	case nil:
	case []any:
		if dirs, ok := pyTOMLStrings(sources); ok {
			for _, dir := range dirs {
				p.addRoot(s.py, dir, "", true)
			}
		} else {
			view.opaque = true
		}
	case *pyTOMLTable:
		for prefix, dest := range sources.fields {
			if dest == "" {
				p.addRoot(s.py, prefix, "", true)
			} else if name, ok := dest.(string); ok {
				first, _, _ := strings.Cut(name, "/")
				p.addOpaqueName(first)
			} else {
				view.opaque = true
			}
		}
	default:
		view.opaque = true
	}
	p.opaqueRoots = p.opaqueRoots || view.opaque
}

func (p *pyProject) readDependencies(root *pyTOMLTable) {
	project := pyTOMLView{raw: root.lookup("project")}
	for _, dep := range project.strings("dependencies") {
		if rel := pyLocalRequirement(dep); rel != "" {
			p.dependencies = append(p.dependencies, rel)
		}
	}
	poetry := pyTOMLView{raw: root.lookup("tool", "poetry")}
	for _, dep := range poetry.table("dependencies") {
		switch options := dep.(type) {
		case string:
		case *pyTOMLTable:
			view := pyTOMLView{raw: options}
			if rel := view.string("path"); rel != "" &&
				view.get("markers") == nil && view.get("optional") != true && view.get("python") == nil && view.get("platform") == nil {
				p.dependencies = append(p.dependencies, rel)
			}
			poetry.opaque = poetry.opaque || view.opaque
		case []any:
			for _, item := range options {
				view := pyTOMLView{raw: item}
				if view.get("path") != nil || view.opaque {
					poetry.opaque = true
				}
			}
		default:
			poetry.opaque = true
		}
	}
	p.opaqueDependencies = p.opaqueDependencies || project.opaque || poetry.opaque
}

func (s *Snapshot) pySelectedRoot(p *pyProject, dir, entry string) {
	name := strings.TrimSuffix(entry, ".py")
	if !pyIdent.MatchString(name) {
		return
	}
	at := path.Join(p.dir, dir, entry)
	if s.py.dirs[at] || strings.HasSuffix(entry, ".py") && s.isFile[at] {
		p.addRoot(s.py, dir, name, true)
	}
}

// setup.cfg uses ConfigParser's section names and indented continuation
// lines. Only setuptools' package discovery options define search roots.
func pySetupCfgRoots(text string) []string {
	var roots []string
	var section, option string
	var indent int
	addWhere := func(value string) {
		for _, dir := range strings.Split(value, ",") {
			if dir = strings.TrimSpace(dir); dir != "" {
				roots = append(roots, dir)
			}
		}
	}
	for line := range strings.Lines(text) {
		part := strings.TrimSpace(line)
		if part == "" || strings.HasPrefix(part, "#") || strings.HasPrefix(part, ";") {
			continue
		}
		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			section, option = part[1:len(part)-1], ""
			continue
		}
		width := len(line) - len(strings.TrimLeft(line, " \t"))
		key, value, found := strings.Cut(part, "=")
		if !found {
			key, value, found = strings.Cut(part, ":")
		}
		switch {
		case section == "options.packages.find" && option == "where" && width > indent:
			addWhere(part)
		case section == "options.packages.find" && strings.TrimSpace(key) == "where" && found:
			option, indent = "where", width
			addWhere(value)
		case section == "options" && option == "package_dir" && width > indent ||
			section == "options.package_dir":
			if found && strings.TrimSpace(key) == "" {
				roots = append(roots, strings.TrimSpace(value))
			}
		default:
			option, indent = strings.TrimSpace(key), width
		}
	}
	return roots
}
