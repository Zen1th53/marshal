package connect

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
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

// Outside Go, require a new call or registration in the named parent file.
// The tree check verifies the references in the combined result.
var comments = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*|(?m:^\s*#[^\n]*)`)
var pythonComments = regexp.MustCompile(`#[^\n]*`)
var invocation = regexp.MustCompile(`<?[\w.$]+\s*\([^;\n]*|<[\w.$]+|[\w.$]+\s*[:=]\s*[\w.$]+`)

// Names a file takes from another one. The words between the import and the path are its names;
// "a as b" and "a: b" are used as b.
var scriptImport = regexp.MustCompile(`(?s)\bimport\s+([^;"'()]*?)\s+from\s*["']([^"'\n]+)["']`)
var scriptRequire = regexp.MustCompile(`(?s)\b(?:const|let|var)\s+([^=;]+?)\s*=\s*(?:await\s+)?(?:require|import)\s*\(\s*["']([^"'\n]+)["']`)
var pythonFrom = regexp.MustCompile(`(?m)^\s*from\s+([\w.]+)\s+import\s+(\([^)]*\)|[^\n]+)`)
var pythonImport = regexp.MustCompile(`(?m)^\s*import\s+([\w.]+)\s+as\s+(\w+)`)
var importedName = regexp.MustCompile(`([\w$]+)(?:\s*(?:\bas\b|:)\s*([\w$]+))?`)

// takenFrom gives the names that this file imports from the branch, with the name of the branch itself.
func takenFrom(text, folder string) *regexp.Regexp {
	base := path.Base(folder)
	names := []string{"(?i:" + regexp.QuoteMeta(base) + ")"}
	take := func(from, list string) {
		if strings.HasPrefix(from, "./") || strings.HasPrefix(from, "../") {
			// A relative path starts at the parent. A sibling can have a child of the same name.
			target := path.Join(path.Dir(folder), from)
			if target != folder && !strings.HasPrefix(target, folder+"/") {
				return
			}
		} else if !slices.Contains(strings.FieldsFunc(from, func(r rune) bool { return r == '/' || r == '.' }), base) {
			return
		}
		for _, name := range importedName.FindAllStringSubmatch(list, -1) {
			if name[2] != "" {
				names = append(names, regexp.QuoteMeta(name[2]))
			} else if name[1] != "type" && name[1] != "as" {
				names = append(names, regexp.QuoteMeta(name[1]))
			}
		}
	}
	for _, found := range scriptImport.FindAllStringSubmatch(text, -1) {
		take(found[2], found[1])
	}
	for _, found := range scriptRequire.FindAllStringSubmatch(text, -1) {
		take(found[2], found[1])
	}
	for _, found := range pythonFrom.FindAllStringSubmatch(text, -1) {
		take(found[1], found[2])
	}
	for _, found := range pythonImport.FindAllStringSubmatch(text, -1) {
		take(found[1], found[2])
	}
	return regexp.MustCompile(`(?:^|[^\w$])(?:` + strings.Join(names, "|") + `)(?:$|[^\w$])`)
}

func addedCall(ctx context.Context, git Git, top, file, folder, before, after string) bool {
	counts := make(map[string]int)
	for _, commit := range []string{before, after} {
		text, _, code := git(ctx, top, "show", commit+":"+file)
		if code != 0 {
			return false
		}
		if path.Ext(file) == ".py" {
			text = pythonComments.ReplaceAllString(text, "")
		} else {
			text = comments.ReplaceAllString(text, "")
		}
		child := takenFrom(text, folder)
		for _, re := range []*regexp.Regexp{scriptImport, scriptRequire, pythonFrom, pythonImport} {
			text = re.ReplaceAllString(text, ";") // an import alone uses nothing
		}
		for _, expr := range invocation.FindAllString(text, -1) {
			if !child.MatchString(expr) {
				continue
			}
			key := strings.Join(strings.Fields(expr), "")
			if commit == before {
				counts[key]++
			} else {
				counts[key]--
				if counts[key] < 0 {
					return true
				}
			}
		}
	}
	return false
}
