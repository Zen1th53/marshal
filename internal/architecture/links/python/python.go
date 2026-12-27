package python

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Use says that a file uses something of another file.
type Use struct {
	From string
	Line int    // the first line that does so
	Name string // what is used
	To   string
}

// Problem is a file of which not every use is known: the first place, in a sentence.
type Problem struct {
	File string
	Line int // or 0
	Text string
}

// Reader reads files in order and says why one cannot be read.
type Reader = func(ctx context.Context, paths []string, visit func(path string, data []byte, problem string)) error

// Reads reports whether a file is in this language.
func Reads(p string) bool { return path.Ext(p) == ".py" }

// Scan holds syntax before names are resolved against the project.
type Scan struct {
	found []site
	whole bool
}

// Parse collects the imports of one file.
func Parse(file string, data []byte) Scan {
	found, whole := sites(string(data))
	return Scan{found, whole}
}

// Read finds the uses between the files among paths. What is not among them, such
// as an installed package, is no use.
func Read(ctx context.Context, paths []string, read Reader, parse func(string, []byte) Scan) ([]Use, []Problem, error) {
	r := settle(paths)
	var uses []Use
	var problems []Problem
	if len(r.code) == 0 {
		return nil, nil, nil
	}
	err := read(ctx, r.code, func(file string, data []byte, problem string) {
		if problem != "" {
			problems = append(problems, Problem{File: file, Text: problem})
			return
		}
		parsed := parse(file, data)
		found, whole := parsed.found, parsed.whole
		var first Problem
		more := 0
		wrong := func(line int, say string) {
			if first.Text == "" {
				first = Problem{File: file, Line: line, Text: say}
			} else {
				more++
			}
		}
		seen := map[string]bool{file: true}
		add := func(line int, name, to string) {
			if to != "" && !seen[to] {
				seen[to] = true
				uses = append(uses, Use{From: file, Line: line, Name: name, To: to})
			}
		}
		for _, s := range found {
			if s.computed {
				wrong(s.line, fmt.Sprintf("%s, line %d: what is loaded is only known when the program runs", file, s.line))
				continue
			}
			named := strings.Repeat(".", s.level) + s.module
			m, known := r.find(file, s)
			if !known {
				wrong(s.line, fmt.Sprintf("%s, line %d: no single file of the project was found for %q", file, s.line, named))
				continue
			}
			last := s.module[strings.LastIndex(s.module, ".")+1:]
			if s.names == nil {
				add(s.line, named, m.file)
				continue
			}
			for _, name := range s.names {
				if inner := r.module(path.Join(m.folder, name)); m.folder != "" && name != "*" && inner != (module{}) {
					add(s.line, strings.TrimPrefix(last+"."+name, "."), inner.file)
				} else if m.file != "" {
					add(s.line, strings.TrimPrefix(last+"."+name, "."), m.file)
				} else if s.level > 0 { // else a folder has the name of an installed package
					wrong(s.line, fmt.Sprintf("%s, line %d: no file of the project was found for %q of %q", file, s.line, name, named))
				}
			}
		}
		if !whole {
			wrong(0, file+" could not be read to its end, so not everything that it uses is known")
		}
		if first.Text != "" {
			if more > 0 {
				first.Text += fmt.Sprintf("; %d more like it", more)
			}
			first.Text += "."
			problems = append(problems, first)
		}
	})
	return uses, problems, err
}

// resolver knows the project's Python files.
type resolver struct {
	code     []string
	files    map[string]bool
	folders  map[string]bool // with Python files in them, also deeper
	projects []string        // folders that are installed as a package, and their "src"
}

func settle(paths []string) *resolver {
	r := &resolver{files: map[string]bool{}, folders: map[string]bool{}}
	for _, p := range paths {
		if ext := path.Ext(p); ext == ".py" || ext == ".pyi" {
			r.files[p] = true
			if ext == ".py" {
				r.code = append(r.code, p)
			}
			for d := path.Dir(p); !r.folders[d]; d = path.Dir(d) {
				r.folders[d] = true
			}
		}
		switch path.Base(p) {
		case "pyproject.toml", "setup.py", "setup.cfg":
			for _, d := range []string{path.Dir(p), path.Join(path.Dir(p), "src")} {
				if !slices.Contains(r.projects, d) {
					r.projects = append(r.projects, d)
				}
			}
		}
	}
	return r
}

// module is a file, a package with its folder and its __init__ file, or a folder
// alone. The empty module is none.
type module struct{ file, folder string }

func (r *resolver) module(p string) module {
	for _, ending := range []string{".py", ".pyi"} {
		if init := path.Join(p, "__init__"+ending); r.files[init] {
			return module{file: init, folder: p}
		}
	}
	for _, ending := range []string{".py", ".pyi"} {
		if r.files[p+ending] {
			return module{file: p + ending}
		}
	}
	if r.folders[p] {
		return module{folder: p}
	}
	return module{}
}

// walk goes down a dotted name. ok is false when it leads to nothing.
func (r *resolver) walk(folder, name string) (module, bool) {
	m := module{folder: folder}
	for part := range strings.SplitSeq(name, ".") {
		if m.folder == "" {
			return module{}, false
		}
		if m = r.module(path.Join(m.folder, part)); m == (module{}) {
			return m, false
		}
	}
	return m, true
}

// find returns the module that a site names. The empty module is not the project's.
// known is false when it should be, but is not found or could be several.
func (r *resolver) find(file string, s site) (m module, known bool) {
	dir := path.Dir(file)
	if s.level > 0 {
		for range s.level - 1 {
			if dir == "." {
				return module{}, false
			}
			dir = path.Dir(dir)
		}
		if s.module == "" {
			m := r.module(dir)
			m.folder = dir
			return m, true
		}
		return r.walk(dir, s.module)
	}
	top, _, _ := strings.Cut(s.module, ".")
	if builtIn[top] {
		return module{}, true
	}
	// The folder in which the file's outermost package lies comes first: Python
	// looks there for a file that is started and for its tests.
	begin := dir
	for begin != "." && r.files[path.Join(begin, "__init__.py")] {
		begin = path.Dir(begin)
	}
	if at := r.module(path.Join(begin, top)); at.file != "" && at.file != file {
		if !standard[top] || begin == dir {
			return r.walk(begin, s.module)
		}
	}
	if standard[top] {
		return module{}, true
	}
	var roots []string
	for d := begin; ; d = path.Dir(d) {
		roots = append(roots, d, path.Join(d, "src"))
		if d == "." {
			break
		}
	}
	for _, group := range [][]string{roots, r.projects} {
		var found []string
		folderOnly := false
		for _, root := range group {
			at := r.module(path.Join(root, top))
			if at == (module{}) || at.file == file && s.module == top || slices.Contains(found, root) {
				continue
			}
			if at.file == "" { // a folder counts only when the whole name leads somewhere
				if _, ok := r.walk(root, s.module); !ok {
					folderOnly = true
					continue
				}
			}
			found = append(found, root)
		}
		switch {
		case len(found) == 1:
			return r.walk(found[0], s.module)
		case len(found) > 1:
			return module{}, false
		case folderOnly && strings.Contains(s.module, "."):
			return module{}, false
		}
	}
	return module{}, true
}
