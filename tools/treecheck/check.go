package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	treeDir = "internal"         // every folder below it is a node, except testdata
	rootDir = "internal/marshal" // the root node's own folder
	cmdDir  = "cmd/marshal"      // the program, which only calls the root
)

// helperNames are names of shared helpers. A tree has none.
var helperNames = map[string]bool{
	"common": true, "util": true, "utils": true, "shared": true, "core": true,
	"types": true, "model": true, "helpers": true, "lib": true, "pkg": true,
}

type problem struct {
	file   string
	line   int
	reason string
}

func (p problem) String() string { return fmt.Sprintf("%s:%d: %s", p.file, p.line, p.reason) }

type checker struct {
	files    fs.FS
	module   string
	nodes    map[string]nodeFile // by folder
	problems []problem
}

// check reads the module in dir and returns everything that breaks the tree.
func check(dir string) ([]problem, error) {
	c := &checker{files: os.DirFS(dir), nodes: map[string]nodeFile{}}
	if err := c.readModule(); err != nil {
		return nil, err
	}
	folders, err := c.findFolders()
	if err != nil {
		return nil, err
	}
	if err := c.checkNodes(folders); err != nil {
		return nil, err
	}
	if err := c.checkPackages(); err != nil {
		return nil, err
	}
	sort.SliceStable(c.problems, func(i, j int) bool {
		a, b := c.problems[i], c.problems[j]
		if a.file != b.file {
			return a.file < b.file
		}
		return a.line < b.line
	})
	return c.problems, nil
}

func (c *checker) report(file string, line int, format string, args ...any) {
	c.problems = append(c.problems, problem{file, line, fmt.Sprintf(format, args...)})
}

func (c *checker) readModule() error {
	data, err := fs.ReadFile(c.files, "go.mod")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			c.module = strings.Trim(f[1], `"`)
			return nil
		}
	}
	return fmt.Errorf("go.mod names no module")
}

// findFolders returns every folder below internal/ that is a node: testdata
// folders and what lies in them are left out.
func (c *checker) findFolders() ([]string, error) {
	var folders []string
	err := fs.WalkDir(c.files, treeDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			c.report(p, 1, "a symbolic link makes a second path into the tree")
		}
		if d.IsDir() && d.Name() == "testdata" {
			return fs.SkipDir
		}
		if d.IsDir() && p != treeDir {
			folders = append(folders, p)
		}
		return nil
	})
	return folders, err
}

// checkPackages reads the imports of every Go file of the module.
func (c *checker) checkPackages() error {
	return fs.WalkDir(c.files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		inTree := within(p, treeDir)
		if d.IsDir() {
			// testdata is never judged. Outside the tree, also leave out the rest
			// of what the go command leaves out.
			name := d.Name()
			if p != "." && (name == "testdata" || !inTree && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_"))) {
				return fs.SkipDir
			}
			if _, err := fs.Stat(c.files, path.Join(p, "go.mod")); p != "." && !inTree && err == nil {
				return fs.SkipDir // another module, which the go command leaves out too
			}
			return nil
		}
		if path.Ext(p) != ".go" || !d.Type().IsRegular() {
			return nil
		}
		return c.checkGoFile(p, inTree)
	})
}

func (c *checker) checkGoFile(file string, inTree bool) error {
	data, err := fs.ReadFile(c.files, file)
	if err != nil {
		return err
	}
	set := token.NewFileSet()
	src, err := parser.ParseFile(set, filepath.FromSlash(file), data, parser.ImportsOnly)
	if err != nil {
		c.report(file, 1, "cannot be read as Go: %v", err)
		return nil
	}
	dir := path.Dir(file)
	if inTree {
		line := set.Position(src.Package).Line
		if _, ok := c.nodes[dir]; !ok {
			c.report(file, line, "this package is outside the tree: %s is not a node", dir)
		}
		if name := strings.TrimSuffix(src.Name.Name, "_test"); helperNames[strings.ToLower(name)] {
			c.report(file, line, "package %s is named as a shared helper", name)
		}
	}
	for _, spec := range src.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if reason := c.refuseImport(dir, imported); reason != "" {
			c.report(file, set.Position(spec.Pos()).Line, "%s", reason)
		}
	}
	return nil
}

// refuseImport says why a package in folder dir may not import a path, or "".
func (c *checker) refuseImport(dir, imported string) string {
	if slices.Contains(strings.Split(imported, "/"), "testdata") {
		return fmt.Sprintf("import of %s: testdata is not checked, so nothing may import it", imported)
	}
	if !within(imported, c.module) {
		return c.refuseThirdParty(dir, imported)
	}
	target := strings.TrimPrefix(strings.TrimPrefix(imported, c.module), "/")
	if target == "" {
		target = "."
	}
	if target == dir { // an external test package imports the package it tests
		return ""
	}
	if dir == cmdDir {
		if target == rootDir {
			return ""
		}
		return fmt.Sprintf("%s may import only the root, not %s", cmdDir, target)
	}
	if !within(dir, treeDir) {
		if within(target, treeDir) {
			return fmt.Sprintf("%s is not part of the tree and may not import %s", dir, target)
		}
		return ""
	}
	if !within(target, treeDir) {
		return fmt.Sprintf("a node may not import %s, which is outside the tree", target)
	}
	from, to := address(dir), address(target)
	if to == "" {
		return fmt.Sprintf("%s imports the root; only a father imports, and only its own children", from)
	}
	if from == "" {
		if !strings.Contains(to, "/") {
			return ""
		}
		return fmt.Sprintf("the root may import only branch heads, not %s", to)
	}
	if branch(from) != branch(to) {
		return fmt.Sprintf("branch %s references branch %s (%s)", branch(from), branch(to), to)
	}
	if path.Dir(to) == from {
		return ""
	}
	what := "not its direct child"
	switch {
	case path.Dir(from) == to:
		what = "its father"
	case path.Dir(from) == path.Dir(to):
		what = "its sibling"
	}
	return fmt.Sprintf("%s imports %s, %s; only a father imports, and only its own children", from, to, what)
}

func (c *checker) refuseThirdParty(dir, imported string) string {
	first, _, _ := strings.Cut(imported, "/")
	if !strings.Contains(first, ".") {
		return "" // the standard library
	}
	if !within(dir, treeDir) || address(dir) == "" {
		return fmt.Sprintf("third-party import %s; only a branch that lists it may use it", imported)
	}
	head := treeDir + "/" + branch(address(dir))
	for _, module := range c.nodes[head].Imports {
		if within(imported, module) {
			return ""
		}
	}
	return fmt.Sprintf("third-party import %s is not listed under \"imports\" in %s/node.json", imported, head)
}

// within reports whether p is base or lies below it.
func within(p, base string) bool {
	return p == base || strings.HasPrefix(p, base+"/")
}

// address turns a folder of the tree into its address.
func address(dir string) string {
	if dir == rootDir {
		return ""
	}
	return strings.TrimPrefix(dir, treeDir+"/")
}

func branch(address string) string {
	first, _, _ := strings.Cut(address, "/")
	return first
}
