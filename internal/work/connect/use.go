package connect

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
)

// Check for a new use in the parent, including passing a child function
// to a registry. An import or a comment alone does not wire anything.
func usesChild(ctx context.Context, git Git, top, file, folder, before, after string) bool {
	read := func(commit string) (map[string]int, bool) {
		text, _, status := git(ctx, top, "show", commit+":"+file)
		if status != 0 {
			return nil, false
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, text, 0)
		if err != nil {
			return nil, false
		}
		names := map[string]bool{}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil || p != folder && !strings.HasSuffix(p, "/"+folder) {
				continue
			}
			name := path.Base(p)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			names[name] = true
		}
		uses := map[string]int{}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			for _, expr := range append(call.Args, call.Fun) {
				if sel, ok := expr.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && names[id.Name] {
						uses[sel.Sel.Name]++
					}
				}
			}
			return true
		})
		return uses, true
	}
	old, ok := read(before)
	if !ok {
		return false
	}
	next, ok := read(after)
	for name, count := range next {
		if ok && count > old[name] {
			return true
		}
	}
	return false
}
