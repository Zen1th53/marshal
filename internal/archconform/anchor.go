package archconform

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// A symbol anchor names a declaration instead of a line: "path#Symbol", or
// "path#Type.Method" for a method. It holds while the file declares the
// symbol, wherever in the file that is, so a pure line shift changes
// nothing; the line shown for it is derived, never stored. Symbol anchors
// are read in a compiled contract; a legacy contract keeps the rules it was
// accepted under, where only a path:line cite is resolved.
var symbolAnchorPattern = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_./-]*)#([A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)?)$`)

// ParseSymbolAnchor reads "path#Symbol". ok is false for any other text.
func ParseSymbolAnchor(ref string) (file, symbol string, ok bool) {
	m := symbolAnchorPattern.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil || strings.Contains(m[1], "..") || strings.HasSuffix(m[1], "/") {
		return "", "", false
	}
	return clean(m[1]), m[2], true
}

const malformedSymbolAnchor = "the symbol reference is malformed (write path#Symbol or path#Type.Method)"

// malformedSymbol reports whether ref has a "#" and is no symbol anchor.
func malformedSymbol(ref string) bool {
	if !strings.Contains(ref, "#") {
		return false
	}
	_, _, ok := ParseSymbolAnchor(ref)
	return !ok
}

// Symbols lists the declarations of one source file by name, each with the
// line it is declared on: functions, types, classes and top-level values,
// and "Type.Method" for the methods of a type or class. known is false for
// a language whose declarations Marshal does not read. Go is parsed;
// TypeScript, JavaScript and Python are scanned with comments and strings
// masked.
func Symbols(file, text string) (decls map[string]int, known bool) {
	switch language, _ := Language(file); language {
	case "Go":
		return goSymbols(file, text), true
	case "JavaScript", "TypeScript":
		masked, _ := maskJS(text)
		return jsSymbols(masked), true
	case "Vue", "Svelte":
		masked, _ := maskScripts(text)
		return jsSymbols(masked), true
	case "Python":
		masked, _ := maskPythonSymbols(text)
		return pySymbols(masked), true
	}
	return nil, false
}

func goSymbols(file, text string) map[string]int {
	out := map[string]int{}
	fset := token.NewFileSet()
	// A file with a syntax error still gives the declarations before it.
	f, _ := parser.ParseFile(fset, file, text, parser.SkipObjectResolution)
	if f == nil {
		return out
	}
	add := func(name string, pos token.Pos) {
		if name != "_" && out[name] == 0 {
			out[name] = fset.Position(pos).Line
		}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) > 0 {
				receiver := goReceiver(d.Recv.List[0].Type)
				if receiver == "" {
					continue
				}
				name = receiver + "." + name
			}
			add(name, d.Name.Pos())
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					add(spec.Name.Name, spec.Name.Pos())
					var members *ast.FieldList
					switch t := spec.Type.(type) {
					case *ast.InterfaceType:
						members = t.Methods
					case *ast.StructType:
						members = t.Fields
					}
					if members != nil {
						for _, field := range members.List {
							for _, n := range field.Names {
								add(spec.Name.Name+"."+n.Name, n.Pos())
							}
						}
					}
				case *ast.ValueSpec:
					for _, n := range spec.Names {
						add(n.Name, n.Pos())
					}
				}
			}
		}
	}
	return out
}

func goReceiver(e ast.Expr) string {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
		case *ast.ParenExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

var (
	jsDeclaration = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(?:async\s+)?(function\s*\*?|class|interface|type|enum|namespace|const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
	jsExported    = regexp.MustCompile(`^(?:module\.)?exports\.([A-Za-z_$][A-Za-z0-9_$]*)\s*=`)
	jsAssigned    = regexp.MustCompile(`^([A-Za-z_$][A-Za-z0-9_$]*)(?:\.prototype)?\.([A-Za-z_$][A-Za-z0-9_$]*)\s*=(?:[^=>]|$)`)
	jsMember      = regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|async|readonly|override|abstract|declare|get|set)\s+)*\*?\s*#?([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:<[^>(]*>)?\s*[(=:?!;]`)
	jsNotAMember  = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "return": true, "catch": true, "function": true, "new": true, "typeof": true, "await": true, "yield": true, "throw": true, "else": true, "do": true, "try": true, "super": true, "this": true, "case": true, "default": true, "delete": true, "void": true}
)

// jsSymbols scans masked TypeScript or JavaScript: declarations at the top
// level of the file, a value assigned to a member there ("app.handle = "
// is app.handle, "Router.prototype.route = " is Router.route), and the
// members of a top-level class or interface.
func jsSymbols(masked string) map[string]int {
	out := map[string]int{}
	// pending is a class or interface whose body has not opened yet: its
	// header may run over several lines and contain object types.
	var nesting symbolNesting
	owner, pending := "", ""
	typeDepth := 0
	for i, line := range strings.Split(masked, "\n") {
		add := func(name string) {
			if out[name] == 0 {
				out[name] = i + 1
			}
		}
		line = strings.TrimLeft(line, " \t")
		if nesting == (symbolNesting{}) && typeDepth == 0 {
			if m := jsDeclaration.FindStringSubmatch(line); m != nil {
				add(m[2])
				pending = ""
				if m[1] == "class" || m[1] == "interface" {
					pending = m[2]
				}
			} else if m := jsExported.FindStringSubmatch(line); m != nil {
				add(m[1])
				pending = ""
			} else if m := jsAssigned.FindStringSubmatch(line); m != nil && m[1] != "module" && m[1] != "exports" {
				add(m[1] + "." + m[2])
				pending = ""
			}
		}
		// Members can start on a new line, at the opening brace, or
		// immediately after another member. Parameter lists and bodies
		// stay out of the scan even when they run across lines.
		atMember := owner != "" && nesting == (symbolNesting{braces: 1})
		for j := range len(line) {
			if atMember {
				if m := jsMember.FindStringSubmatch(line[j:]); m != nil && !jsNotAMember[m[1]] {
					add(owner + "." + m[1])
				}
			}
			c := line[j]
			openedClass := false
			if pending != "" && nesting == (symbolNesting{}) {
				switch {
				case c == '<':
					typeDepth++
				case c == '>' && (j == 0 || line[j-1] != '='):
					typeDepth = max(typeDepth-1, 0)
				case c == '{' && typeDepth == 0:
					owner, pending = pending, ""
					openedClass = true
				case c == ';' && typeDepth == 0:
					pending = ""
				}
			}
			nesting.step(c)
			if nesting.braces == 0 {
				owner = ""
			}
			atMember = owner != "" && nesting == (symbolNesting{braces: 1}) &&
				(openedClass || c == '}' || c == ';')
		}
	}
	return out
}

type symbolNesting struct{ parens, brackets, braces int }

func (n *symbolNesting) step(c byte) {
	switch c {
	case '(':
		n.parens++
	case ')':
		n.parens = max(n.parens-1, 0)
	case '[':
		n.brackets++
	case ']':
		n.brackets = max(n.brackets-1, 0)
	case '{':
		n.braces++
	case '}':
		n.braces = max(n.braces-1, 0)
	}
}

var (
	pyDeclaration      = regexp.MustCompile(`^([ \t]*)(?:async[ \t]+)?(def|class)[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	pySymbolAssignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?::[^=]*)?=(?:[^=]|$)`)
)

// pySymbols scans masked Python: top-level functions, classes and assigned
// names, and "Class.method" for what a class body declares.
func pySymbols(masked string) map[string]int {
	out := map[string]int{}
	type scope struct {
		name   string
		indent int
		class  bool
	}
	var stack []scope
	var nesting symbolNesting
	lines := strings.Split(masked, "\n")
	for i := 0; i < len(lines); i++ {
		lineNumber := i + 1
		line := lines[i]
		if i+1 < len(lines) && strings.HasSuffix(strings.TrimSuffix(line, "\r"), "\\") {
			var joined strings.Builder
			for i+1 < len(lines) {
				head, continued := strings.CutSuffix(strings.TrimSuffix(line, "\r"), "\\")
				if !continued {
					break
				}
				joined.WriteString(head)
				joined.WriteByte(' ')
				i++
				line = lines[i]
			}
			joined.WriteString(line)
			line = joined.String()
		}
		continuation := nesting != (symbolNesting{})
		for j := range len(line) {
			nesting.step(line[j])
		}
		if continuation || strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		add := func(name string) {
			if out[name] == 0 {
				out[name] = lineNumber
			}
		}
		if m := pyDeclaration.FindStringSubmatch(line); m != nil {
			switch {
			case len(stack) == 0:
				add(m[3])
			case stack[len(stack)-1].class:
				add(stack[len(stack)-1].name + "." + m[3])
			}
			stack = append(stack, scope{m[3], indent, m[2] == "class"})
			continue
		}
		if indent == 0 {
			if m := pySymbolAssignment.FindStringSubmatch(line); m != nil {
				add(m[1])
			}
		}
	}
	return out
}

// symbolFinding resolves one symbol anchor in the text of its file.
func symbolFinding(anchor, file, symbol, text string, exists, readable bool) *Finding {
	switch {
	case !exists:
		return &Finding{Kind: KindMissingAnchor, File: anchor, Reason: "no such file"}
	case !readable:
		return &Finding{Kind: KindUnread, File: file, Reason: "anchor file too large or not a regular file"}
	}
	decls, known := Symbols(file, text)
	if !known {
		return &Finding{Kind: KindUnverifiedAnchor, File: anchor, Reason: "the declarations of this language are not read"}
	}
	if decls[symbol] == 0 {
		return &Finding{Kind: KindMissingAnchor, File: anchor, Reason: fmt.Sprintf("%s declares no %s", file, symbol)}
	}
	return nil
}

// AnchorLine is the line a symbol anchor points at in the text of its file
// today, or 0 when the file does not declare the symbol.
func AnchorLine(file, symbol, text string) int {
	decls, _ := Symbols(file, text)
	return decls[symbol]
}

var quotedPath = regexp.MustCompile("`([^`\\s]+)`")

var quotedPathShape = regexp.MustCompile(`^[A-Za-z0-9_.@-][A-Za-z0-9_.@/*#:$-]*$`)

// quotedPaths are the repository paths a text names in backticks: a quoted
// word with a "/" whose first directory is a top-level entry of the tree.
// A symbol, a line reference and a trailing "/", "/*" or "/**" are left off.
func (s *Snapshot) quotedPaths(text string) []string {
	var out []string
	for _, q := range s.quoted(text) {
		out = append(out, q[1])
	}
	return out
}

// quoted is quotedPaths with the quoted word as it is written: [word, path].
func (s *Snapshot) quoted(text string) [][2]string {
	var out [][2]string
	for _, m := range quotedPath.FindAllStringSubmatch(text, -1) {
		word := m[1]
		if !strings.Contains(word, "/") || !quotedPathShape.MatchString(word) || strings.Contains(word, "..") || strings.Contains(word, "://") {
			continue
		}
		if i := strings.IndexAny(word, "#:"); i >= 0 {
			word = word[:i]
		}
		for _, suffix := range []string{"/**", "/*", "/"} {
			word = strings.TrimSuffix(word, suffix)
		}
		if word == "" || strings.Contains(word, "*") {
			continue
		}
		word = clean(word)
		first, _, _ := strings.Cut(word, "/")
		if s.isDir[first] || s.isFile[first] {
			out = append(out, [2]string{m[1], word})
		}
	}
	return out
}

// NeedsReview starts a source anchor or a lifecycle source whose code is
// not where the accepted architecture said: Marshal marks the sentence
// when it writes the next revision, and the owner or a model writes the
// new anchor. Submit admits the mark; the check counts it as undecided,
// never as a pass.
const NeedsReview = "needs review: "

// anchorNeedsCheck reports whether a reference still needs to be resolved.
// A bare file path can anchor any claim. A bare directory can anchor a
// source claim, while a lifecycle source must identify a file.
func (s *Snapshot) anchorNeedsCheck(anchor string, allowDirectory bool) bool {
	if strings.HasPrefix(anchor, NeedsReview) {
		return false
	}
	head := clean(anchorHead(anchor))
	if head == "." {
		return true
	}
	if allowDirectory && s.isDir[head] {
		return false
	}
	return !s.isFile[head] || s.modes[head] != "" || s.unavailable[head] != ""
}

func (s *Snapshot) unresolvedAnchors(anchors []string) []string {
	var out []string
	for _, a := range anchors {
		if s.anchorNeedsCheck(a, true) {
			out = append(out, a)
		}
	}
	return out
}

// marked are the anchors and lifecycle sources of c that wait for review.
func markedForReview(c projectcontext.Contract) []string {
	var out []string
	for _, a := range c.SourceAnchors {
		if strings.HasPrefix(a, NeedsReview) {
			out = append(out, a)
		}
	}
	for _, l := range c.Logic {
		if strings.HasPrefix(l.Source, NeedsReview) {
			out = append(out, l.Source)
		}
	}
	return out
}

// anchorProblems names every reference of a draft that does not resolve in
// the tree: a source anchor whose file, lines or symbol are not there or
// that names no path, a lifecycle source that is neither such an anchor nor
// a file, and a path quoted in the draft's text that does not exist. A path
// inside a declared place where nothing is built yet is planned, not wrong.
func (s *Snapshot) anchorProblems(c projectcontext.Contract) ([]string, error) {
	if s.read == nil {
		return nil, nil
	}
	var out []string
	describe := func(what string, findings []Finding) {
		for _, f := range findings {
			switch f.Kind {
			case KindMissingAnchor, KindUnread:
				out = append(out, fmt.Sprintf("%s %q: %s", what, f.File, f.Reason))
			case KindUnverifiedAnchor:
				reason := "it names no path; start it with path#Symbol, path:line or a file path"
				// "path:Symbol" is a symbol written with the wrong mark.
				if head := anchorHead(f.File); f.Reason == "" {
					if i := strings.LastIndex(head, ":"); i > 0 && i < len(head)-1 && s.isFile[clean(head[:i])] {
						reason = fmt.Sprintf("a symbol is written %s#%s", head[:i], head[i+1:])
					}
				}
				if f.Reason != "" {
					reason = f.Reason
				}
				out = append(out, fmt.Sprintf("%s %q: %s", what, f.File, reason))
			}
		}
	}
	findings, err := checkAnchors(s.unresolvedAnchors(c.SourceAnchors), s.files, s.readAnchorFiles, true)
	if err != nil {
		return nil, err
	}
	describe("source anchor", findings)
	for _, l := range c.Logic {
		if !s.anchorNeedsCheck(l.Source, false) {
			continue
		}
		findings, err := checkAnchors([]string{l.Source}, s.files, s.readAnchorFiles, true)
		if err != nil {
			return nil, err
		}
		describe("source of lifecycle "+l.ID, findings)
	}
	seen := map[string]bool{}
	quoted := func(where, text string) {
		for _, p := range s.quotedPaths(text) {
			if s.isFile[p] || s.isDir[p] || s.planned(c, p) || seen[where+"\x00"+p] {
				continue
			}
			seen[where+"\x00"+p] = true
			out = append(out, fmt.Sprintf("%s names `%s`, which is not in the project", where, p))
		}
	}
	quoted("the purpose", c.Purpose)
	for _, v := range c.Components {
		if !v.Removed {
			quoted("the responsibility of "+v.ID, v.Responsibility)
		}
	}
	for _, text := range c.Invariants {
		quoted("an invariant", text)
	}
	for _, text := range c.ProhibitedChanges {
		quoted("a prohibited change", text)
	}
	for _, conn := range c.Connections {
		if conn.Kind != projectcontext.ConnectionImport {
			quoted(fmt.Sprintf("the connection %s -> %s", conn.From, conn.To), conn.Carries)
		}
	}
	for _, l := range c.Logic {
		for _, step := range l.Steps {
			quoted("lifecycle "+l.ID, step.Label)
		}
		for _, edge := range l.Transitions {
			quoted("lifecycle "+l.ID, edge.Guard)
		}
	}
	sort.Strings(out)
	return out, nil
}

// planned reports whether p lies in a place a part declares where nothing
// is built yet.
func (s *Snapshot) planned(c projectcontext.Contract, p string) bool {
	for _, v := range c.Components {
		if v.Removed {
			continue
		}
		for _, declared := range v.Paths {
			if dir, ok := projectcontext.DirectFiles(declared); ok {
				declared = dir
			}
			if (p == declared || strings.HasPrefix(p, declared+"/") || strings.HasPrefix(declared, p+"/")) && !s.isDir[declared] && !s.isFile[declared] {
				return true
			}
		}
	}
	return false
}
