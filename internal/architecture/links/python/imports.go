package python

import (
	"path"
	"regexp"
	"strings"
)

var searchPath = regexp.MustCompile(`\bsys\s*\.\s*(?:path|meta_path|path_hooks)\b|\bfrom\s+sys\s+import\s+path\b`)

// Imports preserves each site, including namespace packages without __init__.
func Imports(paths []string, data map[string]string, emit func(string, int, string, string, string)) {
	r := settle(paths)
	for _, file := range paths {
		if !r.files[file] {
			continue
		}
		text := data[file]
		masked, _ := mask(text)
		for _, at := range searchPath.FindAllStringIndex(masked, -1) {
			emit(file, 1+strings.Count(text[:at[0]], "\n"), "Python search path", "", "")
		}
		found, whole := sites(text)
		if !whole {
			emit(file, 0, "Python imports", "", "")
		}
		for _, s := range found {
			name := strings.Repeat(".", s.level) + s.module
			m, known := r.find(file, s)
			if s.computed || !known {
				emit(file, s.line, name, "", "")
				continue
			}
			if m == (module{}) {
				top, _, _ := strings.Cut(name, ".")
				if !builtIn[top] && !standard[top] {
					emit(file, s.line, name, "", strings.ReplaceAll(name, ".", "/"))
				}
				continue
			}
			folder := func(m module) string {
				if m.file != "" {
					return path.Dir(m.file)
				}
				return m.folder
			}
			if s.names == nil {
				emit(file, s.line, name, folder(m), "")
				continue
			}
			for _, member := range s.names {
				target := m
				if m.folder != "" && member != "*" {
					if inner := r.module(path.Join(m.folder, member)); inner != (module{}) {
						target = inner
					} else if m.file == "" {
						target = module{}
					}
				}
				emit(file, s.line, name+"."+member, folder(target), "")
			}
		}
	}
}
