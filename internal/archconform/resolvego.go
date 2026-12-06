package archconform

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strconv"
	"strings"
)

// goConstraint is the build constraint a Go file carries, "" when it is
// built everywhere.
func goConstraint(file, text string) string { return "" }

// goUsedNames are the names a file uses from each of its imports
// (pkg.Name), by import path, each name once, in name order. They are text
// for a connection's description only: no edge depends on them. A file that
// does not parse whole gives none.
func goUsedNames(file, text string) map[string][]string {
	f, err := parser.ParseFile(token.NewFileSet(), file, text, parser.SkipObjectResolution)
	if err != nil || f == nil {
		return nil
	}
	local := map[string]string{} // the name the file uses for an import -> its path
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if spec.Name != nil {
			name = spec.Name.Name
		} else if strings.HasPrefix(name, "v") && len(name) > 1 && strings.Trim(name[1:], "0123456789") == "" {
			// A major-version directory ("example.com/lib/v2") is not the
			// package name.
			name = path.Base(path.Dir(p))
		}
		if name == "_" || name == "." {
			continue
		}
		local[name] = p
	}
	if len(local) == 0 {
		return nil
	}
	seen := map[string]map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); ok {
			if p, imported := local[x.Name]; imported {
				if seen[p] == nil {
					seen[p] = map[string]bool{}
				}
				seen[p][sel.Sel.Name] = true
			}
		}
		return true
	})
	out := map[string][]string{}
	for p, names := range seen {
		for name := range names {
			out[p] = append(out[p], name)
		}
		sort.Strings(out[p])
	}
	return out
}
