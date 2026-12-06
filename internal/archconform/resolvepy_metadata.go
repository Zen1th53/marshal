package archconform

import (
	"path"
	"strings"

	"github.com/pelletier/go-toml/v2"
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
		if dir, found, _ := pySetupScriptRoot(text); found {
			add(dir)
		}
		return
	}
	var cfg struct {
		Project struct{ Dependencies []string }
		Envs    map[string]pyHatchEnvironment
		Tool    struct {
			UV     struct{ Workspace pyWorkspace }
			Pytest struct {
				Options *pyTestOptions `toml:"ini_options"`
			}
			Setuptools struct {
				PackageDir map[string]string `toml:"package-dir"`
				Packages   any               `toml:"packages"`
			}
			Poetry struct {
				Packages     []struct{ Include, From, To string }
				Dependencies map[string]any
			}
			Hatch struct {
				Envs  map[string]pyHatchEnvironment
				Build struct {
					PyHatchPaths
					Targets struct{ Wheel PyHatchPaths }
				}
			}
			PDM struct {
				Workspace pyWorkspace
				Build     struct {
					PackageDir string `toml:"package-dir"`
				}
			}
		}
	}
	if err := toml.Unmarshal([]byte(text), &cfg); err != nil {
		return
	}
	if base == "hatch.toml" {
		p.workspaces = append(p.workspaces, pyHatchWorkspace(cfg.Envs))
		return
	}
	if cfg.Tool.Pytest.Options != nil {
		s.pyAddTestConfig(dir, *cfg.Tool.Pytest.Options, 2)
	}
	p.workspaces = append(p.workspaces, cfg.Tool.UV.Workspace, cfg.Tool.PDM.Workspace, pyHatchWorkspace(cfg.Tool.Hatch.Envs))
	for _, dep := range cfg.Tool.Poetry.Dependencies {
		if options, ok := dep.(map[string]any); ok {
			if rel, ok := options["path"].(string); ok && options["markers"] == nil && options["optional"] != true && options["python"] == nil && options["platform"] == nil {
				p.dependencies = append(p.dependencies, rel)
			}
		}
	}
	for _, dep := range cfg.Project.Dependencies {
		if rel := pyLocalRequirement(dep); rel != "" {
			p.dependencies = append(p.dependencies, rel)
		}
	}
	if dir, ok := cfg.Tool.Setuptools.PackageDir[""]; ok {
		add(dir)
	}
	if packages, ok := cfg.Tool.Setuptools.Packages.(map[string]any); ok {
		if find, ok := packages["find"].(map[string]any); ok {
			if where, ok := find["where"].([]any); ok {
				for _, entry := range where {
					if dir, ok := entry.(string); ok {
						add(dir)
					}
				}
			}
		}
	}
	for _, entry := range cfg.Tool.Poetry.Packages {
		if entry.To == "" && path.Base(entry.Include) == entry.Include {
			s.pySelectedRoot(p, entry.From, entry.Include)
		}
	}
	hatch := cfg.Tool.Hatch.Build
	for _, paths := range []PyHatchPaths{hatch.PyHatchPaths, hatch.Targets.Wheel} {
		for _, pkg := range paths.Packages {
			s.pySelectedRoot(p, path.Dir(pkg), path.Base(pkg))
		}
		switch sources := paths.Sources.(type) {
		case []any:
			for _, prefix := range sources {
				if dir, ok := prefix.(string); ok {
					add(dir)
				}
			}
		case map[string]any:
			for prefix, dest := range sources {
				if dest == "" {
					add(prefix)
				}
			}
		}
	}
	if dir := cfg.Tool.PDM.Build.PackageDir; dir != "" {
		add(dir)
	}
}

// PyHatchPaths mirrors Hatch wheel file selection and path rewriting.
type PyHatchPaths struct {
	Packages []string
	Sources  any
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
