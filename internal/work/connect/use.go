package connect

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Check for a new use in the parent: a call, a child function passed to a registry, or data that
// the parent hands on. An import or a comment alone does not wire anything.
func usesChild(file, before, after, folder string) bool {
	old, ok := goUses(file, before, fromParent(file, folder))
	if !ok {
		return false
	}
	next, _ := goUses(file, after, fromParent(file, folder))
	for name, count := range next {
		if count > old[name] {
			return true
		}
	}
	return false
}

// goUses counts the names of the branch that stand in the code of a Go file.
func goUses(file, text string, leads leading) (map[string]int, bool) {
	f, err := parser.ParseFile(token.NewFileSet(), file, text, 0)
	if err != nil {
		return nil, false
	}
	names, others := map[string]bool{}, map[string]bool{}
	unnamed, another := false, false // an import of the branch gives no name; its folder cannot be one
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		switch {
		case err != nil:
		case imp.Name != nil && leads(p):
			names[imp.Name.Name] = true
		case leads(p):
			names[plainName(path.Base(p))], unnamed = true, true
			another = another || !token.IsIdentifier(path.Base(p))
		case imp.Name != nil:
			others[imp.Name.Name] = true
		default:
			others[plainName(path.Base(p))] = true
		}
	}
	is := func(id *ast.Ident) bool { return names[id.Name] || unnamed && names[plainName(id.Name)] }
	if another && !stands(f, is) {
		// The package has a name of its own then. Go lets no import stand unused, so it is one that
		// nothing else in the file explains.
		is = func(id *ast.Ident) bool { return id.Obj == nil && !others[id.Name] && !others[plainName(id.Name)] }
	}
	of := valuesOf(f, is)
	uses := map[string]int{}
	unused := map[ast.Expr]bool{} // a value given to nothing but "_", or only a type
	onlyType := func(t ast.Expr) {
		if t == nil {
			return
		}
		ast.Inspect(t, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				unused[sel] = true
			}
			return true
		})
	}
	blank := func(names, values []ast.Expr) {
		for _, name := range names {
			if id, ok := name.(*ast.Ident); !ok || id.Name != "_" {
				return
			}
		}
		for _, value := range values {
			unused[value] = true
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			blank(n.Lhs, n.Rhs)
		case *ast.Field:
			onlyType(n.Type)
		case *ast.TypeSpec:
			onlyType(n.Type)
		case *ast.ValueSpec:
			onlyType(n.Type)
			var names []ast.Expr
			for _, name := range n.Names {
				names = append(names, name)
			}
			blank(names, n.Values)
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok && is(id) && !unused[n] {
				uses[n.Sel.Name]++
			}
		case *ast.CallExpr:
			if method, ok := n.Fun.(*ast.SelectorExpr); ok && of.has(method.X) {
				uses[method.Sel.Name]++
			}
		}
		return true
	})
	return uses, true
}

// values finds the values in a file whose type is one of the branch. A branch can be used only
// through the methods of such a value, as in "var cart basket.Cart" and then "cart.Set(id, 1)".
type values struct {
	is     func(*ast.Ident) bool // the name of the branch's package
	fields map[string]bool       // struct fields by name; false when another field of that name has another type
}

func valuesOf(f *ast.File, is func(*ast.Ident) bool) values {
	v := values{is, map[string]bool{}}
	ast.Inspect(f, func(n ast.Node) bool {
		s, ok := n.(*ast.StructType)
		if !ok {
			return true
		}
		for _, field := range s.Fields.List {
			names := field.Names
			if t, ok := bare(field.Type).(*ast.SelectorExpr); ok && len(names) == 0 {
				names = []*ast.Ident{t.Sel} // an embedded type gives its name
			}
			for _, name := range names {
				same, seen := v.fields[name.Name]
				v.fields[name.Name] = v.typed(field.Type) && (same || !seen)
			}
		}
		return true
	})
	return v
}

// bare is a type without its pointer.
func bare(t ast.Expr) ast.Expr {
	if p, ok := t.(*ast.StarExpr); ok {
		return p.X
	}
	return t
}

// typed reports whether a type is one of the branch, or a list or map of it.
func (v values) typed(t ast.Expr) bool {
	switch t := t.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && v.is(id)
	case *ast.StarExpr:
		return v.typed(t.X)
	case *ast.ParenExpr:
		return v.typed(t.X)
	case *ast.ArrayType:
		return v.typed(t.Elt)
	case *ast.Ellipsis:
		return v.typed(t.Elt)
	case *ast.MapType:
		return v.typed(t.Value)
	}
	return false
}

func (v values) has(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.ParenExpr:
		return v.has(x.X)
	case *ast.StarExpr:
		return v.has(x.X)
	case *ast.UnaryExpr:
		return x.Op == token.AND && v.has(x.X)
	case *ast.IndexExpr:
		return v.has(x.X)
	case *ast.SelectorExpr:
		return v.fields[x.Sel.Name]
	case *ast.Ident:
		if x.Obj == nil {
			return false
		}
		switch d := x.Obj.Decl.(type) {
		case *ast.ValueSpec:
			return v.typed(d.Type)
		case *ast.Field:
			return v.typed(d.Type)
		case *ast.AssignStmt:
			return v.assigned(d, x.Name)
		}
	}
	return false
}

// assigned reports whether a short declaration gives this name such a value: itself, or one of a
// list or map in a loop.
func (v values) assigned(d *ast.AssignStmt, name string) bool {
	at := slices.IndexFunc(d.Lhs, func(l ast.Expr) bool { id, ok := l.(*ast.Ident); return ok && id.Name == name })
	if at < 0 {
		return false
	}
	if loop, ok := d.Rhs[0].(*ast.UnaryExpr); ok && loop.Op == token.RANGE {
		return at == 1 && v.has(loop.X)
	}
	return len(d.Lhs) == len(d.Rhs) && v.has(d.Rhs[at])
}

// plainName is a name as a folder and its package have it in common, such as giftwrap for gift-wrap.
func plainName(name string) string {
	return strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(name))
}

// stands reports whether such a name stands before a point in the code.
func stands(f *ast.File, is func(*ast.Ident) bool) (found bool) {
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			id, ok := sel.X.(*ast.Ident)
			found = found || ok && is(id)
		}
		return !found
	})
	return found
}

// Outside Go, require a new call, registration or other use in the named parent file.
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

// leading tells whether an import path of one file leads into the branch.
type leading func(from string) bool

// fromParent is for a file of the parent.
func fromParent(file, folder string) leading {
	if path.Ext(file) == ".go" {
		return func(from string) bool { return from == folder || strings.HasSuffix(from, "/"+folder) }
	}
	return func(from string) bool { return fromBranch(from, folder) }
}

// fromAnywhere is for any other file. Only a path that surely leads there counts.
func fromAnywhere(file, folder, module string) leading {
	switch path.Ext(file) {
	case ".go":
		return func(from string) bool { return module != "" && from == module+"/"+folder }
	case ".py":
		return func(from string) bool {
			from = strings.ReplaceAll(from, ".", "/")
			return from == folder || strings.HasPrefix(from, folder+"/")
		}
	}
	return func(from string) bool {
		target := path.Join(path.Dir(file), from)
		return strings.HasPrefix(from, ".") && (target == folder || strings.HasPrefix(target, folder+"/"))
	}
}

func fromBranch(from, folder string) bool {
	if strings.HasPrefix(from, "./") || strings.HasPrefix(from, "../") {
		// A relative path starts at the parent. A sibling can have a child of the same name.
		target := path.Join(path.Dir(folder), from)
		return target == folder || strings.HasPrefix(target, folder+"/")
	}
	return slices.Contains(strings.FieldsFunc(from, func(r rune) bool { return r == '/' || r == '.' }), path.Base(folder))
}

// imported gives the names that this file imports from the branch.
func imported(text string, leads leading) (names []string) {
	take := func(from, list string) {
		if !leads(from) {
			return
		}
		for _, name := range importedName.FindAllStringSubmatch(list, -1) {
			if name[2] != "" {
				names = append(names, name[2])
			} else if name[1] != "type" && name[1] != "as" {
				names = append(names, name[1])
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
	return names
}

// takenFrom matches a name that this file imports from the branch, or the name of the branch itself.
func takenFrom(text, folder string) *regexp.Regexp {
	names := []string{"(?i:" + regexp.QuoteMeta(path.Base(folder)) + ")"}
	for _, name := range imported(text, func(from string) bool { return fromBranch(from, folder) }) {
		names = append(names, regexp.QuoteMeta(name))
	}
	return regexp.MustCompile(`(?:^|[^\w$])(?:` + strings.Join(names, "|") + `)(?:$|[^\w$])`)
}

// A branch can offer data, which nobody calls. Its parent uses it by handing it on.
var scriptExport = regexp.MustCompile(`\bexport\s+([^;"'()]*?)\s*from\s*["']([^"'\n]+)["']`)
var onlyTypes = regexp.MustCompile(`\bimport\s+type\s*[{*\w][^;"'()]*?\s+from\s*["'][^"'\n]+["']|\btype\s+[\w$]+(?:\s+as\s+[\w$]+)?`)
var longText = regexp.MustCompile("(?s)\"\"\".*?\"\"\"|\x27\x27\x27.*?\x27\x27\x27")
var shortText = regexp.MustCompile(`"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'`)
var template = regexp.MustCompile("(?s)`(?:\\\\.|[^`\\\\])*`")
var inTemplate = regexp.MustCompile(`\$\{[^}]*\}`)
var identifier = regexp.MustCompile(`[\w$]+`)

// handedOn counts where the names that a file imports from the branch stand in its code. The
// imports themselves, texts, fields and keys of the same name are left out.
func handedOn(text string, leads leading) map[string]int {
	uses := map[string]int{}
	for _, found := range scriptExport.FindAllStringSubmatch(text, -1) {
		if leads(found[2]) && !strings.HasPrefix(found[1], "type ") {
			uses["export from"]++
		}
	}
	names := imported(onlyTypes.ReplaceAllString(text, ""), leads)
	for _, re := range []*regexp.Regexp{scriptExport, scriptImport, scriptRequire, pythonFrom, pythonImport, longText, shortText} {
		text = re.ReplaceAllString(text, ";")
	}
	text = template.ReplaceAllStringFunc(text, func(s string) string { return strings.Join(inTemplate.FindAllString(s, -1), ";") })
	for _, at := range identifier.FindAllStringIndex(text, -1) {
		name := text[at[0]:at[1]]
		if !slices.Contains(names, name) {
			continue
		}
		before, after := strings.TrimSpace(text[:at[0]]), strings.TrimSpace(text[at[1]:])
		field := strings.HasSuffix(before, ".") && !strings.HasSuffix(before, "...")
		key := strings.HasPrefix(after, ":") && (strings.HasSuffix(before, "{") || strings.HasSuffix(before, ","))
		if !field && !key {
			uses[name]++
		}
	}
	return uses
}

func addedCall(file, before, after, folder string) bool {
	counts := make(map[string]int)
	var handed [2]map[string]int
	for i, text := range []string{before, after} {
		text = withoutComments(file, text)
		handed[i] = handedOn(text, fromParent(file, folder))
		child := takenFrom(text, folder)
		for _, re := range []*regexp.Regexp{scriptImport, scriptRequire, pythonFrom, pythonImport} {
			text = re.ReplaceAllString(text, ";") // an import alone uses nothing
		}
		for _, expr := range invocation.FindAllString(text, -1) {
			if !child.MatchString(expr) {
				continue
			}
			key := strings.Join(strings.Fields(expr), "")
			if i == 0 {
				counts[key]++
			} else {
				counts[key]--
				if counts[key] < 0 {
					return true
				}
			}
		}
	}
	for name, count := range handed[1] {
		if count > handed[0][name] {
			return true
		}
	}
	return false
}
