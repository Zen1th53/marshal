package within

import (
	"cmp"
	"context"
	"errors"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
)

// Use says that a file uses something that other files of its package define.
type Use struct {
	From string
	Line int
	Name string   // with the package, such as "command.Lefthook.LoadConfig"
	To   []string // several when each build has its own
}

// Read finds the uses between the files of one folder, by path. A folder can have
// several packages, such as one of tests beside the package. Imports are not followed:
// what only an imported type could tell is left out, never guessed.
func Read(ctx context.Context, files map[string][]byte) ([]Use, error) {
	set := token.NewFileSet()
	packages := map[string][]*ast.File{}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		// A file with a syntax error still gives what could be read of it.
		if f, _ := parser.ParseFile(set, p, files[p], parser.ParseComments); f != nil && !alone(f) {
			packages[f.Name.Name] = append(packages[f.Name.Name], f)
		}
	}
	var out []Use
	for _, name := range slices.Sorted(maps.Keys(packages)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out = append(out, read(set, name, packages[name])...)
	}
	return out, nil
}

// alone reports a file that never builds with its package, such as a generator.
func alone(f *ast.File) bool {
	for _, group := range f.Comments {
		if group.Pos() > f.Package {
			break
		}
		for _, c := range group.List {
			if x, err := constraint.Parse(c.Text); err == nil && constraint.IsGoBuild(c.Text) && needsIgnore(x) {
				return true
			}
		}
	}
	return false
}

func needsIgnore(x constraint.Expr) bool {
	switch x := x.(type) {
	case *constraint.TagExpr:
		return x.Tag == "ignore"
	case *constraint.AndExpr:
		return needsIgnore(x.X) || needsIgnore(x.Y)
	}
	return false
}

type nothing struct{}

func (nothing) Import(string) (*types.Package, error) {
	return nil, errors.New("imports are not followed")
}

// definition is one top-level name, or a method, in one file.
type definition struct {
	name     string
	from, to token.Pos
}

func read(set *token.FileSet, name string, files []*ast.File) []Use {
	file := func(at token.Pos) string { return set.PositionFor(at, false).Filename }
	defined := map[string][]definition{} // by file
	where := map[string][]string{}       // a definition to its files
	for _, f := range files {
		for _, d := range definitions(f) {
			at := file(d.from)
			defined[at] = append(defined[at], d)
			if !slices.Contains(where[d.name], at) {
				where[d.name] = append(where[d.name], at)
			}
		}
	}
	info := types.Info{Uses: map[*ast.Ident]types.Object{}}
	config := types.Config{Importer: nothing{}, FakeImportC: true, Error: func(error) {}}
	pkg, _ := config.Check(name, set, files, &info) // the imports are missing, so there is always an error

	type found struct {
		Use
		rank int // a name of the package tells more than a field
	}
	best := map[string]found{} // the one to show for a file and the files it uses
	for id, object := range info.Uses {
		if object.Pkg() != pkg || !object.Pos().IsValid() {
			continue
		}
		from, in := file(id.Pos()), file(object.Pos())
		if from == in {
			continue
		}
		i := slices.IndexFunc(defined[in], func(d definition) bool { return d.from <= object.Pos() && object.Pos() < d.to })
		if i < 0 {
			continue
		}
		d := defined[in][i]
		to := where[d.name]
		if slices.Contains(to, from) { // the file has one of its own
			continue
		}
		x := found{Use: Use{From: from, Line: set.PositionFor(id.Pos(), false).Line, Name: name + "." + d.name, To: to}}
		switch {
		case strings.HasSuffix("."+d.name, "."+object.Name()):
			if strings.Contains(d.name, ".") {
				x.rank = 1
			}
		default: // a field, or a method of an interface
			x.Name += "." + object.Name()
			x.rank = 2
		}
		key := from + "\n" + strings.Join(to, "\n")
		old, there := best[key]
		if !there || cmp.Or(cmp.Compare(x.rank, old.rank), cmp.Compare(x.Line, old.Line), cmp.Compare(x.Name, old.Name)) < 0 {
			best[key] = x
		}
	}
	var out []Use
	for _, key := range slices.Sorted(maps.Keys(best)) {
		out = append(out, best[key].Use)
	}
	slices.SortStableFunc(out, func(a, b Use) int { return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.Line, b.Line)) })
	return out
}

func definitions(f *ast.File) []definition {
	var out []definition
	add := func(name string, n ast.Node) { out = append(out, definition{name, n.Pos(), n.End()}) }
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				add(d.Name.Name, d)
			} else if len(d.Recv.List) == 1 {
				add(receiver(d.Recv.List[0].Type)+"."+d.Name.Name, d)
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					add(s.Name.Name, s)
				case *ast.ValueSpec:
					for i, name := range s.Names { // the last one has the type and the values
						end := s.End()
						if i+1 < len(s.Names) {
							end = s.Names[i+1].Pos()
						}
						out = append(out, definition{name.Name, name.Pos(), end})
					}
				}
			}
		}
	}
	return out
}

func receiver(t ast.Expr) string {
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.ParenExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}
