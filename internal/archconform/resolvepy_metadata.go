package archconform

import (
	"path"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func (s *Snapshot) pyPackaging(file, text string, p *pyProject) {
	add := func(dir string) { p.addRoot(s.py, dir, "") }
	if file == "setup.cfg" {
		for _, dir := range pySetupCfgRoots(text) {
			add(dir)
		}
		return
	}
	if file != "pyproject.toml" {
		return // executable setup.py supplies no declarative search path
	}
	var cfg struct {
		Tool struct {
			Setuptools struct {
				PackageDir map[string]string `toml:"package-dir"`
				Packages   any               `toml:"packages"`
			}
			Poetry struct {
				Packages []struct{ Include, From, To string }
			}
			Hatch struct {
				Build struct {
					PyHatchPaths
					Targets struct{ Wheel PyHatchPaths }
				}
			}
			PDM struct {
				Build struct {
					PackageDir string `toml:"package-dir"`
				}
			}
		}
	}
	if err := toml.Unmarshal([]byte(text), &cfg); err != nil {
		return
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
		p.addRoot(s.py, dir, name)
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
