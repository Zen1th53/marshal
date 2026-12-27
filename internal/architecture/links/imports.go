package links

import (
	"context"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path"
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
	settings := map[string]string{}
	packages := map[string]bool{}
	for _, p := range paths {
		if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			packages[path.Dir(p)] = true
		}
		if path.Base(p) == "go.mod" || path.Base(p) == "go.work" {
			settings[p] = data[p]
		}
	}
	resolve := goResolver(settings, emit)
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
		for _, imp := range f.Imports {
			spec, err := strconv.Unquote(imp.Path.Value)
			line := set.PositionFor(imp.Pos(), false).Line
			if err != nil || !fs.ValidPath(spec) || spec == "." || strings.Contains(spec, "\\") {
				emit(p, line, spec, "", "")
				continue
			}
			targets := resolve(p, spec)
			if len(targets) == 0 {
				first, _, _ := strings.Cut(spec, "/")
				if !strings.Contains(first, ".") {
					continue // Go keeps such names for its own library
				}
				emit(p, line, spec, "", spec)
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

// goResolver applies local replacements before module names for both map and guard.
func goResolver(settings map[string]string, emit func(string, int, string, string, string)) func(string, string) []string {
	byFolder := map[string]binding{}
	var modules []binding
	replacements := map[string][]binding{}
	for _, p := range slices.Sorted(maps.Keys(settings)) {
		dir := path.Dir(p)
		block := ""
		for line := range strings.SplitSeq(settings[p], "\n") {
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
				byFolder[dir] = binding{name, dir}
				modules = append(modules, byFolder[dir])
			case "replace":
				i := slices.Index(fields, "=>")
				if i < 2 || i+1 >= len(fields) {
					emit(p, 0, "module replacements", "", "")
					continue
				}
				target := fields[i+1]
				if strings.HasPrefix(target, "`") || strings.HasPrefix(target, "\"") {
					_, rest, _ := strings.Cut(line, "=>")
					quoted, err := strconv.Unquote(strings.TrimSpace(rest))
					if err != nil {
						emit(p, 0, "module replacements", "", "")
						continue
					}
					target = quoted
				}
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

	return func(p, spec string) []string {
		var nearest binding
		var local []binding
		for dir := path.Dir(p); ; dir = path.Dir(dir) {
			local = append(local, replacements[dir]...)
			if nearest.folder == "" {
				nearest = byFolder[dir]
			}
			if dir == "." {
				break
			}
		}

		if targets := resolveGo(local, spec); len(targets) > 0 {
			return targets
		}
		targets := resolveGo(modules, spec)
		if len(targets) > 1 && nearest.folder != "" {
			if own := resolveGo([]binding{nearest}, spec); len(own) > 0 && slices.Contains(targets, own[0]) {
				return own
			}
		}
		return targets
	}
}
