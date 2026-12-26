package links

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Use says that a file uses something of another file.
type Use struct {
	From string
	Line int      // the first line that does so
	Name string   // what is used
	To   []string // the file that defines it; several when each build has its own, or when an import names nothing
}

// Problem is a file whose uses are not all known.
type Problem struct {
	File string
	Line int // or 0
	Text string
}

// Reader reads files in order and says why one cannot be read.
type Reader func(ctx context.Context, paths []string, visit func(path string, data []byte, problem string)) error

type goFile struct {
	path, pkg string
	imports   []imported
	names     []spot            // names that this file does not define itself
	selected  map[string][]spot // by package name in this file: what is used of it
	external  bool              // a package of tests beside the package
}

type imported struct {
	alias, spec string
	line        int
}

type spot struct {
	name string
	line int
}

type goPackage struct {
	name    string
	files   []string            // without tests
	defines map[string][]string // name to files
}

type goScan struct {
	file    goFile
	defined []string
	failed  bool
}

func scanGo(p string, data []byte) goScan {
	f, defined, err := readFile(p, data)
	return goScan{f, defined, err != nil}
}

// readGo finds the uses between the Go files among paths.
func readGo(ctx context.Context, paths []string, read Reader, parse func(string, []byte) goScan) ([]Use, []Problem, error) {
	var asked []string
	for _, p := range paths {
		if (strings.HasSuffix(p, ".go") || path.Base(p) == "go.mod" || path.Base(p) == "go.work") && !ignored(p) {
			asked = append(asked, p)
		}
	}
	settings := map[string]string{}
	packages := map[string]*goPackage{}
	var files []goFile
	var problems []Problem
	err := read(ctx, asked, func(p string, data []byte, problem string) {
		if problem != "" {
			problems = append(problems, Problem{File: p, Text: problem})
			return
		}
		if path.Base(p) == "go.mod" || path.Base(p) == "go.work" {
			settings[p] = string(data)
			return
		}
		parsed := parse(p, data)
		f, defined := parsed.file, parsed.defined
		if parsed.failed {
			problems = append(problems, Problem{File: p, Text: p + " has a syntax error, so what it uses is not known"})
			return
		}
		key := path.Dir(p)
		if f.external {
			key += " tests"
		}
		k := packages[key]
		if k == nil {
			k = &goPackage{defines: map[string][]string{}}
			packages[key] = k
		}
		if !strings.HasSuffix(p, "_test.go") {
			k.name = f.pkg
			k.files = append(k.files, p)
		}
		for _, name := range defined {
			k.defines[name] = append(k.defines[name], p)
		}
		files = append(files, f)
	})
	if err != nil {
		return nil, nil, err
	}
	resolve := goResolver(settings, func(p string, line int, name, _, _ string) {
		problems = append(problems, Problem{File: p, Line: line, Text: p + " has unreadable " + name})
	})
	var uses []Use
	for _, f := range files {
		seen := map[string]bool{}
		add := func(line int, name string, to []string) {
			if key := strings.Join(to, "\n"); len(to) > 0 && !slices.Contains(to, f.path) && !seen[key] {
				seen[key] = true
				uses = append(uses, Use{From: f.path, Line: line, Name: name, To: to})
			}
		}
		own := path.Dir(f.path)
		if f.external {
			own += " tests"
		}
		for _, n := range f.names {
			add(n.line, n.name, packages[own].defines[n.name])
		}
		for _, i := range f.imports {
			for _, folder := range resolve(f.path, i.spec) {
				k := packages[folder]
				if k == nil {
					continue
				}
				alias := i.alias
				if alias == "" {
					alias = k.name
				}
				known := false
				selected := f.selected[alias]
				if alias == "." {
					selected = f.names
				}
				for _, s := range selected {
					if !ast.IsExported(s.name) {
						continue
					}
					if to := k.defines[s.name]; len(to) > 0 {
						known = true
						add(s.line, k.name+"."+s.name, to)
					}
				}
				if !known {
					add(i.line, i.spec, k.files)
				}
			}
		}
	}
	sort.SliceStable(uses, func(i, j int) bool {
		if uses[i].From != uses[j].From {
			return uses[i].From < uses[j].From
		}
		return uses[i].Line < uses[j].Line
	})
	return uses, problems, nil
}

// ignored reports what the go command leaves out.
func ignored(p string) bool {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, "_") || strings.HasPrefix(part, ".") || i < len(parts)-1 && part == "testdata" {
			return true
		}
	}
	return false
}

func readFile(p string, data []byte) (goFile, []string, error) {
	set := token.NewFileSet()
	tree, err := parser.ParseFile(set, p, data, 0)
	if err != nil {
		return goFile{}, nil, err
	}
	line := func(at token.Pos) int { return set.PositionFor(at, false).Line }
	f := goFile{path: p, pkg: tree.Name.Name, selected: map[string][]spot{}}
	f.external = strings.HasSuffix(p, "_test.go") && strings.HasSuffix(f.pkg, "_test")
	for _, i := range tree.Imports {
		spec, _ := strconv.Unquote(i.Path.Value)
		one := imported{spec: spec, line: line(i.Pos())}
		if i.Name != nil {
			one.alias = i.Name.Name
		}
		f.imports = append(f.imports, one)
	}
	// What the parser could not resolve inside the file is a package's name or
	// a name that another file of the package defines.
	open := map[*ast.Ident]bool{}
	for _, id := range tree.Unresolved {
		open[id] = true
		f.names = append(f.names, spot{id.Name, line(id.Pos())})
	}
	ast.Inspect(tree, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := s.X.(*ast.Ident); ok && open[x] {
				f.selected[x.Name] = append(f.selected[x.Name], spot{s.Sel.Name, line(s.Sel.Pos())})
			}
		}
		return true
	})
	var defined []string
	for _, d := range tree.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name.Name != "init" && d.Name.Name != "main" && d.Name.Name != "_" {
				defined = append(defined, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					defined = append(defined, s.Name.Name)
				case *ast.ValueSpec:
					for _, name := range s.Names {
						if name.Name != "_" {
							defined = append(defined, name.Name)
						}
					}
				}
			}
		}
	}
	return f, defined, nil
}
