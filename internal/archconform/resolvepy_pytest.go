package archconform

import (
	"path"
	"slices"
	"strings"
	"unicode"
)

type pyTestOptions struct {
	Pythonpath  any
	Addopts     any
	PythonFiles any
	Testpaths   any
}

type pyTestConfig struct {
	opaque   bool
	priority int
	paths    []string
	mode     string
	patterns []string
	testDirs []string
}

func (s *Snapshot) pyReadTestINI(dir, filename, text string) {
	section, priority := "pytest", 3
	switch filename {
	case "setup.cfg":
		section, priority = "tool:pytest", 0
	case "tox.ini":
		priority = 1
	}
	values := map[string]string{}
	var active, found bool
	var key string
	var indent int
	for line := range strings.Lines(text) {
		part := strings.TrimSpace(line)
		if part == "" || strings.HasPrefix(part, "#") || strings.HasPrefix(part, ";") {
			continue
		}
		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			active = part == "["+section+"]"
			found = found || active
			key = ""
			continue
		}
		if !active {
			continue
		}
		width := len(line) - len(strings.TrimLeft(line, " \t"))
		if key != "" && width > indent {
			values[key] += " " + part
			continue
		}
		i := strings.IndexAny(part, "=:")
		if i >= 0 {
			key, indent = strings.TrimSpace(part[:i]), width
			values[key] = strings.TrimSpace(part[i+1:])
		}
	}
	if found || filename == "pytest.ini" || filename == ".pytest.ini" {
		s.pyAddTestConfig(dir, pyTestOptions{values["pythonpath"], values["addopts"], values["python_files"], values["testpaths"]}, priority, false)
	}
}

func (s *Snapshot) pyAddTestConfig(dir string, options pyTestOptions, priority int, opaque bool) {
	if current, ok := s.py.testConfigs[dir]; ok && current.priority > priority {
		return
	}
	patterns, patternsOK := pyTestWords(options.PythonFiles)
	paths, pathsOK := pyTestWords(options.Pythonpath)
	testpaths, testpathsOK := pyTestWords(options.Testpaths)
	args, argsOK := pyTestWords(options.Addopts)
	cfg := pyTestConfig{
		priority: priority,
		mode:     "prepend",
		patterns: patterns,
		opaque:   opaque || !patternsOK || !pathsOK || !testpathsOK || !argsOK,
	}
	for _, rel := range paths {
		root := pyRepositoryPath(dir, rel)
		if root != "" && s.py.dirs[root] && !slices.Contains(cfg.paths, root) {
			cfg.paths = append(cfg.paths, root)
		}
	}
	for _, rel := range testpaths {
		if entry := pyRepositoryPath(dir, rel); entry != "" {
			cfg.testDirs = append(cfg.testDirs, entry)
		}
	}
	for i, arg := range args {
		if mode, ok := strings.CutPrefix(arg, "--import-mode="); ok {
			cfg.mode = mode
		} else if arg == "--import-mode" && i+1 < len(args) {
			cfg.mode = args[i+1]
		}
	}
	s.py.testConfigs[dir] = cfg
}

func pyTestWords(raw any) ([]string, bool) {
	switch value := raw.(type) {
	case nil:
		return nil, true
	case []any:
		return pyTOMLStrings(value)
	case string:
		var words []string
		var word strings.Builder
		var quote rune
		var escaped bool
		for _, c := range value {
			switch {
			case escaped:
				word.WriteRune(c)
				escaped = false
			case c == '\\' && quote != '\'':
				escaped = true
			case quote != 0:
				if c == quote {
					quote = 0
				} else {
					word.WriteRune(c)
				}
			case c == '\'' || c == '"':
				quote = c
			case unicode.IsSpace(c):
				if word.Len() > 0 {
					words = append(words, word.String())
					word.Reset()
				}
			default:
				word.WriteRune(c)
			}
		}
		if quote != 0 || escaped {
			return nil, false
		}
		if word.Len() > 0 {
			words = append(words, word.String())
		}
		return words, true
	}
	return nil, false
}

func (s *Snapshot) pyTestBase(file string) string {
	dir := path.Dir(file)
	for dir != "." && s.pyIsPackage(dir) {
		dir = path.Dir(dir)
	}
	return dir
}

func pyIsTest(file string) bool {
	name := path.Base(file)
	return name == "conftest.py" || strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py")
}

func (s *Snapshot) pyTestContext(file string, project *pyProject) (pyTestConfig, []string, bool) {
	var cfg pyTestConfig
	var conftests []string
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if base := s.py.conftests[dir]; base != "" {
			conftests = append(conftests, base)
		}
		if found, ok := s.py.testConfigs[dir]; ok && cfg.mode == "" {
			cfg = found
		}
		if dir == project.dir || dir == "." {
			break
		}
	}
	test := pyIsTest(file)
	if len(cfg.patterns) > 0 && path.Base(file) != "conftest.py" {
		test = slices.ContainsFunc(cfg.patterns, func(pattern string) bool {
			matched, _ := path.Match(pattern, path.Base(file))
			return matched
		})
	}
	if len(cfg.testDirs) > 0 && len(conftests) == 0 {
		test = test && slices.ContainsFunc(cfg.testDirs, func(dir string) bool {
			return dir == "." || file == dir || strings.HasPrefix(file, dir+"/")
		})
	}
	if cfg.mode == "" && len(conftests) > 0 {
		cfg.mode = "prepend"
	}
	if cfg.mode != "prepend" && cfg.mode != "append" {
		return cfg, nil, test
	}
	if test {
		conftests = append([]string{s.pyTestBase(file)}, conftests...)
	}
	return cfg, conftests, test
}
