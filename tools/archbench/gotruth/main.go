// Command gotruth builds an independent Go import graph from a pinned checkout.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
)

type site struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Spec   string `json:"spec"`
	Target string `json:"target"`
}

type graph struct {
	Sites []site            `json:"sites"`
	Notes []string          `json:"notes"`
	Paths map[string]string `json:"package_paths"`
	Files map[string]string `json:"file_packages"`
}

type listedPackage struct {
	Dir, ImportPath                              string
	GoFiles, CgoFiles, TestGoFiles, XTestGoFiles []string
	Imports, TestImports, XTestImports           []string
	Error                                        *struct{ Err string }
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gotruth <checkout>; read JSON array of tracked paths on stdin")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root string) error {
	var files []string
	if err := json.NewDecoder(os.Stdin).Decode(&files); err != nil {
		return err
	}
	g := graph{Paths: map[string]string{}, Files: map[string]string{}}
	modules := map[string][]string{}
	for _, file := range files {
		if path.Base(file) == "go.mod" && !ignoredDir(path.Dir(file)) {
			modules[path.Dir(file)] = nil
		}
	}
	for _, file := range files {
		if !strings.HasSuffix(file, ".go") || ignoredDir(path.Dir(file)) || strings.HasPrefix(path.Base(file), "_") || strings.HasPrefix(path.Base(file), ".") {
			continue
		}
		for dir := path.Dir(file); ; dir = path.Dir(dir) {
			if owned, exists := modules[dir]; exists {
				modules[dir] = append(owned, file)
				break
			}
			if dir == "." {
				break
			}
		}
	}
	tracked := map[string]bool{}
	for _, file := range files {
		tracked[file] = true
	}
	dirs := make([]string, 0, len(modules))
	for dir := range modules {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	active := map[string]string{}
	for _, dir := range dirs {
		if len(modules[dir]) == 0 {
			continue
		}
		mod, err := os.ReadFile(filepath.Join(root, dir, "go.mod"))
		if err != nil {
			return err
		}
		module := modfile.ModulePath(mod)
		if module == "" {
			g.Notes = append(g.Notes, dir+": go.mod has no module path")
			continue
		}
		packages, listErr := list(filepath.Join(root, dir), "./...")
		if listErr != "" {
			g.Notes = append(g.Notes, dir+": go/parser fallback ("+listErr+")")
			targets := map[string]string{}
			for _, file := range modules[dir] {
				target := path.Dir(file)
				pkg := module
				if target != dir {
					relative, err := filepath.Rel(dir, target)
					if err != nil {
						return err
					}
					pkg = module + "/" + filepath.ToSlash(relative)
				}
				active[file] = pkg
				if !strings.HasSuffix(file, "_test.go") {
					targets[pkg] = target
				}
			}
			for pkg, target := range targets {
				g.Paths[pkg] = target
			}
			continue
		}
		g.Notes = append(g.Notes, dir+": go list")
		packages = includeExplicitImports(root, dir, module, packages, &g)
		for _, p := range packages {
			dir, err := filepath.Rel(root, p.Dir)
			if err != nil {
				return err
			}
			dir = filepath.ToSlash(dir)
			g.Paths[p.ImportPath] = dir
			for _, names := range [][]string{p.GoFiles, p.CgoFiles, p.TestGoFiles, p.XTestGoFiles} {
				for _, name := range names {
					file := path.Join(dir, name)
					if tracked[file] {
						active[file] = p.ImportPath
					}
				}
			}
		}
	}
	for _, file := range files {
		pkg, exists := active[file]
		if !exists {
			continue
		}
		g.Files[file] = pkg
		positions := token.NewFileSet()
		tree, err := parser.ParseFile(positions, filepath.Join(root, file), nil, parser.ImportsOnly)
		if err != nil {
			g.Notes = append(g.Notes, file+": imports could not be parsed")
			continue
		}
		for _, spec := range tree.Imports {
			name, err := strconv.Unquote(spec.Path.Value)
			target, internal := g.Paths[name]
			if err == nil && internal {
				g.Sites = append(g.Sites, site{file, positions.Position(spec.Pos()).Line, name, target})
			}
		}
	}
	return json.NewEncoder(os.Stdout).Encode(g)
}

func ignoredDir(dir string) bool {
	for _, part := range strings.Split(dir, "/") {
		if part != "." && (strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") || part == "vendor" || part == "testdata") {
			return true
		}
	}
	return false
}

// The ./... wildcard omits directories such as testdata. A package in
// one of those directories still contributes an edge when imported by name.
func includeExplicitImports(root, dir, module string, packages []listedPackage, g *graph) []listedPackage {
	known := map[string]bool{}
	for _, pkg := range packages {
		known[pkg.ImportPath] = true
	}
	for offset := 0; offset < len(packages); {
		current := packages[offset:]
		offset = len(packages)
		var extra []string
		for _, pkg := range current {
			for _, imports := range [][]string{pkg.Imports, pkg.TestImports, pkg.XTestImports} {
				for _, spec := range imports {
					relative, local := strings.CutPrefix(spec, module+"/")
					if !local || known[spec] {
						continue
					}
					known[spec] = true
					if info, err := os.Stat(filepath.Join(root, dir, relative)); err == nil && info.IsDir() {
						extra = append(extra, "./"+relative)
					}
				}
			}
		}
		if len(extra) == 0 {
			break
		}
		sort.Strings(extra)
		additional, reason := list(filepath.Join(root, dir), extra...)
		if reason != "" {
			g.Notes = append(g.Notes, dir+": explicit internal imports did not load ("+reason+")")
			break
		}
		g.Notes = append(g.Notes, dir+": go list included explicitly imported packages outside ./...")
		packages = append(packages, additional...)
	}
	return packages
}

func list(dir string, patterns ...string) ([]listedPackage, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", append([]string{"list", "-json", "-mod=readonly"}, patterns...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local",
		"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOFLAGS=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, "60-second limit"
	}
	if err != nil {
		switch {
		case strings.Contains(stderr.String(), "requires go >="):
			return nil, "newer toolchain required"
		case strings.Contains(stderr.String(), "go.mod updates needed"):
			return nil, "module metadata needs updates"
		case strings.Contains(stderr.String(), "no packages"):
			return nil, "no packages"
		default:
			return nil, "module did not load"
		}
	}
	var packages []listedPackage
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var pkg listedPackage
		err := dec.Decode(&pkg)
		if err == io.EOF {
			break
		}
		if err != nil || pkg.Error != nil {
			return nil, "package metadata error"
		}
		packages = append(packages, pkg)
	}
	if len(packages) == 0 {
		return nil, "no packages"
	}
	return packages, ""
}
