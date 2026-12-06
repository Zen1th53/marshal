package archconform

import (
	"path"
	"strings"
)

// goMod is what Marshal reads from one go.mod.
type goMod struct {
	module string
	// replaces maps a replaced module path to the local directory (a
	// repository path) its replace directive points at.
	replaces map[string]string
}

// goDirectives splits go.mod or go.work text into directives: the verb and
// the fields of each line, with block forms ("verb ( ... )") flattened and
// comments dropped. It is a small hand-written reader, enough for the
// module, replace and use directives; it never fails, it only reads less.
func goDirectives(text string) [][]string {
	var out [][]string
	block := ""
	for _, line := range strings.Split(text, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := goFields(line)
		if len(fields) == 0 {
			continue
		}
		if block != "" {
			if fields[0] == ")" {
				block = ""
				continue
			}
			out = append(out, append([]string{block}, fields...))
			continue
		}
		if len(fields) >= 2 && fields[1] == "(" {
			block = fields[0]
			continue
		}
		out = append(out, fields)
	}
	return out
}

// goFields splits a line on spaces, keeping a quoted or back-quoted string
// as one field without its quotes.
func goFields(line string) []string {
	var out []string
	for i := 0; i < len(line); {
		c := line[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '"' || c == '`':
			j := i + 1
			for j < len(line) && line[j] != c {
				j++
			}
			out = append(out, line[i+1:j])
			i = j + 1
		case c == '(' || c == ')':
			out = append(out, string(c))
			i++
		default:
			j := i
			for j < len(line) && line[j] != ' ' && line[j] != '\t' && line[j] != '\r' && line[j] != '(' && line[j] != ')' {
				j++
			}
			out = append(out, line[i:j])
			i = j
		}
	}
	return out
}

// localGoPath is the repository path a go.mod or go.work in dir means by a
// file-system path, or "" when the path is not a local one inside the tree
// (a module path with a version, an absolute path, a path above the root).
func localGoPath(dir, p string) string {
	if !strings.HasPrefix(p, "./") && !strings.HasPrefix(p, "../") && p != "." && p != ".." {
		return ""
	}
	joined := path.Join(dir, p)
	if joined == ".." || strings.HasPrefix(joined, "../") || path.IsAbs(joined) {
		return ""
	}
	return clean(joined)
}

// parseGoMod reads the module line and every replace directive that points
// at a local directory, in line and block form.
func parseGoMod(text, dir string) goMod {
	mod := goMod{replaces: map[string]string{}}
	for _, d := range goDirectives(text) {
		switch d[0] {
		case "module":
			if len(d) >= 2 && mod.module == "" {
				mod.module = d[1]
			}
		case "replace":
			// replace old [version] => new [version]
			arrow := -1
			for i, f := range d {
				if f == "=>" {
					arrow = i
				}
			}
			if arrow < 2 || arrow+1 >= len(d) {
				continue
			}
			if local := localGoPath(dir, d[arrow+1]); local != "" {
				mod.replaces[d[1]] = local
			}
		}
	}
	return mod
}

// goWorkUses reads the directories a go.work uses.
func goWorkUses(text, dir string) []string {
	var out []string
	for _, d := range goDirectives(text) {
		if d[0] == "use" && len(d) >= 2 {
			if local := localGoPath(dir, d[1]); local != "" {
				out = append(out, local)
			}
		}
	}
	return out
}

// GoModule reads the module path from go.mod text.
func GoModule(gomod string) string { return parseGoMod(gomod, ".").module }

// goPackage resolves a Go import written in file to a directory of the
// tree. local is false for an import no module of the tree supplies.
//
// The module that supplies an import is the one with the longest module
// path prefixing it. When several directories declare that module path, the
// importing module's own go.mod decides first (a replace directive pointing
// at a local directory, then the module itself), then a go.work at or above
// the importing module, then the shallowest declaring directory.
//
// mismatch is set when a replace directive points the import at a
// directory whose go.mod declares another module path, or that has no
// go.mod: the go command refuses that build, so the import is charged to
// nobody.
func (s *Snapshot) goPackage(file, spec string) (dir string, local, mismatch bool) {
	own, hasOwn := s.moduleOf(file)
	best := ""
	consider := func(module string) {
		if module != "" && (spec == module || strings.HasPrefix(spec, module+"/")) && len(module) > len(best) {
			best = module
		}
	}
	for module := range s.modules.byPath {
		consider(module)
	}
	if hasOwn {
		for module := range s.modules.replaces[own] {
			consider(module)
		}
	}
	if best == "" {
		return "", false, false
	}
	at := ""
	switch {
	case hasOwn && s.modules.replaces[own][best] != "":
		at = s.modules.replaces[own][best]
		if declared, has := s.modules.byDir[at]; has && declared != best || !has && !s.isFile[path.Join(at, "go.mod")] {
			return "", true, true
		}
	case hasOwn && s.modules.byDir[own] == best:
		at = own
	default:
		if hasOwn {
			for work, uses := range s.modules.works {
				if work != "." && own != work && !strings.HasPrefix(own, work+"/") {
					continue
				}
				for _, used := range uses {
					if s.modules.byDir[used] == best && (at == "" || used < at) {
						at = used
					}
				}
			}
		}
		if at == "" {
			if dirs := s.modules.byPath[best]; len(dirs) > 0 {
				at = dirs[0]
			}
		}
	}
	if at == "" {
		return "", false, false
	}
	return clean(path.Join(at, strings.TrimPrefix(strings.TrimPrefix(spec, best), "/"))), true, false
}
