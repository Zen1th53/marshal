package lookup

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// The kinds of a row. "use" holds every line of one name in one file.
const definitions = "('function','method','type','const','var','test')"

type entry struct {
	name, kind, receiver, target string
	line, end                    int
	places                       []int
}

type parsed struct {
	language, pkg string
	lines         int
	entries       []entry
}

func parse(p, text string) parsed {
	out := parsed{language: language(p), lines: countLines(text)}
	switch {
	case path.Base(p) == "go.mod":
		for n, line := range strings.Split(text, "\n") {
			if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
				out.entries = append(out.entries, entry{name: strings.Trim(f[1], `"`), kind: "module", line: n + 1, end: n + 1})
				break
			}
		}
	case out.language == "go" && parseGo(p, text, &out):
	default:
		parseOther(text, &out)
	}
	return out
}

func countLines(text string) int {
	n := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		n++
	}
	return n
}

// uses collects the lines of each name in the order of the file.
type uses struct {
	order []string
	lines map[string][]int
}

func (u *uses) add(name string, line int) {
	if u.lines == nil {
		u.lines = map[string][]int{}
	}
	at := u.lines[name]
	if at == nil {
		u.order = append(u.order, name)
	} else if at[len(at)-1] == line {
		return
	}
	u.lines[name] = append(at, line)
}

func (u *uses) entries() []entry {
	var out []entry
	for _, name := range u.order {
		at := u.lines[name]
		out = append(out, entry{name: name, kind: "use", line: at[0], end: at[0], places: at})
	}
	return out
}

// everywhere are the names that nobody asks for. Other built-in names are kept: a
// method may be called close or delete.
var everywhere = map[string]bool{"_": true, "nil": true, "true": true, "false": true}

// parseGo reads a Go file. A file with a syntax error is read by pattern.
func parseGo(p, text string, out *parsed) bool {
	set := token.NewFileSet()
	tree, err := parser.ParseFile(set, p, text, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	line := func(at token.Pos) int { return set.PositionFor(at, false).Line }
	first := func(doc *ast.CommentGroup, at token.Pos) int {
		if doc != nil {
			at = doc.Pos()
		}
		return line(at)
	}
	add := func(e entry) { out.entries = append(out.entries, e) }
	out.pkg = tree.Name.Name
	about := ""
	if tree.Doc != nil {
		about, _, _ = strings.Cut(strings.TrimSpace(tree.Doc.Text()), "\n")
	}
	add(entry{name: out.pkg, kind: "package", target: about, line: line(tree.Name.Pos()), end: line(tree.Name.Pos())})
	defined := map[token.Pos]bool{tree.Name.Pos(): true}
	for _, d := range tree.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			e := entry{name: d.Name.Name, kind: "function", line: first(d.Doc, d.Pos()), end: line(d.End())}
			if d.Recv != nil && len(d.Recv.List) > 0 {
				e.kind, e.receiver = "method", receiver(d.Recv.List[0].Type)
			} else if strings.HasSuffix(p, "_test.go") {
				for _, start := range []string{"Test", "Benchmark", "Example", "Fuzz"} {
					if strings.HasPrefix(e.name, start) {
						e.kind = "test"
					}
				}
			}
			defined[d.Name.Pos()] = true
			add(e)
		case *ast.GenDecl:
			for _, s := range d.Specs {
				from, to := line(s.Pos()), line(s.End())
				if !d.Lparen.IsValid() {
					from, to = first(d.Doc, d.Pos()), line(d.End())
				}
				switch s := s.(type) {
				case *ast.TypeSpec:
					if d.Lparen.IsValid() {
						from = first(s.Doc, s.Pos())
					}
					defined[s.Name.Pos()] = true
					add(entry{name: s.Name.Name, kind: "type", line: from, end: to})
				case *ast.ValueSpec:
					if d.Lparen.IsValid() {
						from = first(s.Doc, s.Pos())
					}
					for _, name := range s.Names {
						defined[name.Pos()] = true
						if name.Name != "_" {
							add(entry{name: name.Name, kind: d.Tok.String(), line: from, end: to})
						}
					}
				case *ast.ImportSpec:
					target, _ := strconv.Unquote(s.Path.Value)
					add(entry{name: path.Base(target), kind: "import", target: target, line: line(s.Pos()), end: line(s.End())})
				}
			}
		}
	}
	var u uses
	ast.Inspect(tree, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && !defined[id.Pos()] && !everywhere[id.Name] {
			u.add(id.Name, line(id.Pos()))
		}
		return true
	})
	out.entries = append(out.entries, u.entries()...)
	return true
}

func receiver(t ast.Expr) string {
	for {
		switch r := t.(type) {
		case *ast.StarExpr:
			t = r.X
		case *ast.ParenExpr:
			t = r.X
		case *ast.IndexExpr:
			t = r.X
		case *ast.IndexListExpr:
			t = r.X
		case *ast.Ident:
			return r.Name
		default:
			return ""
		}
	}
}

// Other languages are read by pattern: a line that begins like a definition, the
// lines below it that are indented deeper, and every word that is a name.
var (
	otherDefinition = regexp.MustCompile(`^(\s*)(?:(?:export|default|declare|public|private|protected|internal|static|final|abstract|async|readonly|pub(?:\([a-z]+\))?|open|override|suspend|data|sealed)\s+)*(function\*?|func|fun|fn|def|class|interface|trait|enum|struct|type|const|let|var)\s+([A-Za-z_$][\w$]*)`)
	otherImport     = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(?\s*|\brequire\s*\(\s*)["']([^"']+)["']`)
	word            = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
)

var otherKinds = map[string]string{
	"class": "type", "interface": "type", "trait": "type", "enum": "type", "struct": "type", "type": "type",
	"const": "const", "let": "var", "var": "var",
}

var proseLanguages = map[string]bool{"md": true, "txt": true, "text": true, "json": true, "sum": true, "lock": true, "svg": true, "csv": true}

func parseOther(text string, out *parsed) {
	if proseLanguages[out.language] {
		return // found by plain search
	}
	lines := strings.Split(text, "\n")
	var u uses
	for n, line := range lines {
		if len(line) > 2000 {
			continue // generated
		}
		defined := ""
		if m := otherDefinition.FindStringSubmatch(line); m != nil {
			kind := otherKinds[m[2]]
			if kind == "" {
				kind = "function"
			}
			if kind != "const" && kind != "var" || m[1] == "" {
				defined = m[3]
				out.entries = append(out.entries, entry{name: defined, kind: kind, line: n + 1, end: blockEnd(lines, n)})
			}
		}
		for _, m := range otherImport.FindAllStringSubmatch(line, -1) {
			out.entries = append(out.entries, entry{name: path.Base(m[1]), kind: "import", target: m[1], line: n + 1, end: n + 1})
		}
		for _, w := range word.FindAllString(line, -1) {
			if w == defined {
				defined = "" // the definition itself; a second one on the line is a use
				continue
			}
			if len(w) > 1 {
				u.add(w, n+1)
			}
		}
	}
	out.entries = append(out.entries, u.entries()...)
}

// blockEnd returns the last line, counted from 1, of the block that begins at
// line n: what is indented deeper, and the bracket that closes it.
func blockEnd(lines []string, n int) int {
	depth := indent(lines[n])
	end := n
	for i := n + 1; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if indent(lines[i]) > depth {
			end = i
			continue
		}
		if indent(lines[i]) < depth || !strings.ContainsAny(line[:1], "{})]") {
			break
		}
		end = i
		if line != "{" && !strings.HasSuffix(line, "{") && !strings.HasSuffix(line, ":") {
			break
		}
	}
	return end + 1
}

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

func joinInts(list []int) string {
	var b strings.Builder
	for i, n := range list {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(n))
	}
	return b.String()
}

func splitInts(text string) []int {
	var out []int
	for part := range strings.SplitSeq(text, ",") {
		if n, err := strconv.Atoi(part); err == nil {
			out = append(out, n)
		}
	}
	return out
}
