package links

import (
	"context"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/links/python"
	"github.com/Zen1th53/marshal/internal/architecture/links/script"
)

// Imports emits each declaration, including repeated and unused imports.
// An empty folder and external name together mean unresolved.
func Imports(data map[string]string, emit func(file string, line int, name, folder, external string)) {
	paths := slices.Sorted(maps.Keys(data))
	goImports(paths, data, emit)
	python.Imports(paths, data, emit)
	read := func(_ context.Context, paths []string, visit func(string, []byte, string)) error {
		for _, p := range paths {
			visit(p, []byte(data[p]), "")
		}
		return nil
	}
	script.Imports(paths, data, read, emit)
}

type binding struct{ prefix, folder string }

func goImports(paths []string, data map[string]string, emit func(string, int, string, string, string)) {
	var modules []binding
	replacements := map[string][]binding{}
	packages := map[string]bool{}
	for _, p := range paths {
		dir := path.Dir(p)
		if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			packages[dir] = true
		}
		if path.Base(p) != "go.mod" && path.Base(p) != "go.work" {
			continue
		}
		block := ""
		for line := range strings.SplitSeq(data[p], "\n") {
			line, _, _ = strings.Cut(line, "//")
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if fields[0] == ")" {
				block = ""
				continue
			}
			if block != "" {
				fields = append([]string{block}, fields...)
			}
			if len(fields) < 2 {
				continue
			}
			if fields[1] == "(" {
				block = fields[0]
				continue
			}
			name := strings.Trim(fields[1], "`\"")
			switch fields[0] {
			case "module":
				modules = append(modules, binding{name, dir})
			case "replace":
				i := slices.Index(fields, "=>")
				if i < 2 || i+1 >= len(fields) {
					emit(p, 0, "module replacements", "", "")
					continue
				}
				target := strings.Trim(fields[i+1], "`\"")
				if strings.HasPrefix(target, ".") || path.IsAbs(target) || strings.Contains(target, "\\") {
					folder := path.Join(dir, target)
					if path.IsAbs(target) || strings.Contains(target, "\\") || !fs.ValidPath(folder) {
						folder = ""
					}
					replacements[dir] = append(replacements[dir], binding{name, folder})
				}
			}
		}
	}
	for _, p := range paths {
		if !strings.HasSuffix(p, ".go") {
			continue
		}
		set := token.NewFileSet()
		f, err := parser.ParseFile(set, p, data[p], parser.ImportsOnly)
		if err != nil {
			emit(p, 0, "Go imports", "", "")
			continue
		}
		var local []binding
		for dir := path.Dir(p); ; dir = path.Dir(dir) {
			local = append(local, replacements[dir]...)
			if dir == "." {
				break
			}
		}
		for _, imp := range f.Imports {
			spec, err := strconv.Unquote(imp.Path.Value)
			line := set.PositionFor(imp.Pos(), false).Line
			if err != nil || !fs.ValidPath(spec) || spec == "." || strings.Contains(spec, "\\") {
				emit(p, line, spec, "", "")
				continue
			}
			targets := resolveGo(local, spec)
			if len(targets) == 0 {
				targets = resolveGo(modules, spec)
			}
			if len(targets) == 0 {
				first, _, _ := strings.Cut(spec, "/")
				if !strings.Contains(first, ".") {
					if spec == "C" {
						continue
					}
					if info, err := os.Stat(filepath.Join(runtime.GOROOT(), "src", spec)); err == nil && info.IsDir() {
						continue
					}
					emit(p, line, spec, "", "")
				} else {
					emit(p, line, spec, "", spec)
				}
				continue
			}
			for _, dir := range targets {
				if !packages[dir] {
					dir = ""
				}
				emit(p, line, spec, dir, "")
			}
		}
	}
}

func resolveGo(list []binding, spec string) []string {
	var out []string
	longest := 0
	for _, b := range list {
		if len(b.prefix) < longest || spec != b.prefix && !strings.HasPrefix(spec, b.prefix+"/") {
			continue
		}
		if len(b.prefix) > longest {
			longest = len(b.prefix)
			out = nil
		}
		target := b.folder
		if target != "" {
			target = path.Join(target, spec[longest:])
		}
		out = append(out, target)
	}
	return out
}
