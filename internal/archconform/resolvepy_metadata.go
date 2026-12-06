package archconform

import (
	"path"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/tamnd/gopapy/v2/parser2"
	"github.com/tamnd/gopapy/v2/symbols2"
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
		if dir, ok := pySetupScriptRoot(text); ok {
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
		p.workspaces = append(p.workspaces, cfg.Envs["default"].Workspace)
		return
	}
	if cfg.Tool.Pytest.Options != nil {
		s.pyAddTestConfig(dir, *cfg.Tool.Pytest.Options, 2)
	}
	p.workspaces = append(p.workspaces, cfg.Tool.UV.Workspace, cfg.Tool.PDM.Workspace, cfg.Tool.Hatch.Envs["default"].Workspace)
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

// A setup script can supply a root through a literal argument to a directly
// imported setuptools setup function. Computed configuration is opaque.
func pySetupScriptRoot(text string) (string, bool) {
	if !strings.Contains(text, "package_dir") {
		return "", false
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if _, why := pyLex(text); why != "" {
		return "", false
	}
	module, err := parser2.ParseFile("", text)
	if err != nil {
		return "", false
	}
	symbols := symbols2.Build(module).Root.Symbols
	bare, qualified := map[string]bool{}, map[string]bool{}
	var call *parser2.Call
	for _, stmt := range module.Body {
		switch n := stmt.(type) {
		case *parser2.ImportFrom:
			if n.Level != 0 || n.Module != "setuptools" {
				continue
			}
			for _, alias := range n.Names {
				if alias.Name == "setup" {
					bare[pySetupBindingName(alias)] = true
				}
			}
		case *parser2.Import:
			for _, alias := range n.Names {
				if alias.Name == "setuptools" {
					qualified[pySetupBindingName(alias)] = true
				}
			}
		case *parser2.ExprStmt:
			c, ok := n.Value.(*parser2.Call)
			if !ok {
				continue
			}
			var binding string
			switch fn := c.Func.(type) {
			case *parser2.Name:
				if bare[fn.Id] {
					binding = fn.Id
				}
			case *parser2.Attribute:
				if lib, ok := fn.Value.(*parser2.Name); ok && fn.Attr == "setup" && qualified[lib.Id] {
					binding = lib.Id
				}
			}
			if binding != "" && symbols[binding] != nil && len(symbols[binding].BindSites) == 1 {
				if call != nil {
					return "", false
				}
				call = c
			}
		}
	}
	if call == nil || len(call.Args) != 0 {
		return "", false
	}
	var dirs *parser2.Dict
	for _, kw := range call.Keywords {
		switch kw.Arg {
		case "":
			return "", false
		case "package_dir":
			if dirs != nil {
				return "", false
			}
			dirs, _ = kw.Value.(*parser2.Dict)
			if dirs == nil {
				return "", false
			}
		}
	}
	if dirs == nil {
		return "", false
	}
	var root string
	var found bool
	for i, key := range dirs.Keys {
		name, ok := pySetupString(key)
		if !ok {
			return "", false
		}
		if name == "" {
			root, found = pySetupString(dirs.Values[i])
			if !found {
				return "", false
			}
		}
	}
	return root, found
}

func pySetupBindingName(alias *parser2.Alias) string {
	if alias.Asname != "" {
		return alias.Asname
	}
	return alias.Name
}

func pySetupString(expr parser2.Expr) (string, bool) {
	c, ok := expr.(*parser2.Constant)
	if !ok || c.Kind != "str" {
		return "", false
	}
	value, ok := c.Value.(string)
	return value, ok && !strings.ContainsRune(value, '\\')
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
