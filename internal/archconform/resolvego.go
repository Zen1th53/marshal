package archconform

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strconv"
	"strings"
)

// goKnownOS and goKnownArch are the names the go command reads as a build
// constraint at the end of a file name (name_linux.go, name_arm64_test.go).
var (
	goKnownOS = map[string]bool{"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "hurd": true, "illumos": true, "ios": true,
		"js": true, "linux": true, "nacl": true, "netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "wasip1": true, "windows": true, "zos": true}
	goKnownArch = map[string]bool{"386": true, "amd64": true, "amd64p32": true, "arm": true, "armbe": true, "arm64": true, "arm64be": true, "loong64": true,
		"mips": true, "mipsle": true, "mips64": true, "mips64le": true, "mips64p32": true, "mips64p32le": true, "ppc": true, "ppc64": true, "ppc64le": true,
		"riscv": true, "riscv64": true, "s390": true, "s390x": true, "sparc": true, "sparc64": true, "wasm": true}
)

// goConstraint is the build constraint a Go file carries, "" when it is
// built everywhere: what its name says (name_GOOS.go, name_GOARCH.go,
// name_GOOS_GOARCH.go) and what its header says (a //go:build line, or the
// older // +build lines). Marshal reads the file whatever the constraint
// says; the constraint only labels the uses found in it.
func goConstraint(file, text string) (string, error) {
	// Every term must hold; one said twice (open_linux.go with
	// //go:build linux) is said once.
	var all constraint.Expr
	said := map[string]bool{}
	var and func(x constraint.Expr)
	and = func(x constraint.Expr) {
		if both, ok := x.(*constraint.AndExpr); ok {
			and(both.X)
			and(both.Y)
			return
		}
		if said[x.String()] {
			return
		}
		said[x.String()] = true
		if all == nil {
			all = x
		} else {
			all = &constraint.AndExpr{X: all, Y: x}
		}
	}
	// As the go command reads a name: up to its first dot, from its first
	// underscore on, without a closing "_test".
	name, _, _ := strings.Cut(path.Base(file), ".")
	if i := strings.Index(name, "_"); i >= 0 {
		parts := strings.Split(name[i:], "_")
		if n := len(parts); n > 0 && parts[n-1] == "test" {
			parts = parts[:n-1]
		}
		switch n := len(parts); {
		case n >= 2 && goKnownOS[parts[n-2]] && goKnownArch[parts[n-1]]:
			and(&constraint.TagExpr{Tag: parts[n-2]})
			and(&constraint.TagExpr{Tag: parts[n-1]})
		case n >= 1 && (goKnownOS[parts[n-1]] || goKnownArch[parts[n-1]]):
			and(&constraint.TagExpr{Tag: parts[n-1]})
		}
	}
	x, err := goHeaderConstraint(text)
	if err != nil {
		return "", err
	}
	if x != nil {
		and(x)
	}
	if all == nil {
		return "", nil
	}
	// A single header tag can share the source string's storage. Keep only
	// the constraint so extracted facts do not retain oversized source files.
	return strings.Clone(all.String()), nil
}

// goHeaderConstraint reads the constraint a file's header states, the way
// the go command reads it. A //go:build line anywhere above the first code
// decides alone, and a second one is an error. Without one, every
// // +build line counts that stands above the
// last blank line before the first line that is not a // comment.
func goHeaderConstraint(text string) (constraint.Expr, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	goBuild := ""
	end := 0
	ended, inBlock := false, false
	rest := text
lines:
	for len(rest) > 0 {
		line := rest
		if i := strings.IndexByte(line, '\n'); i >= 0 {
			line, rest = line[:i], rest[i+1:]
		} else {
			rest = ""
		}
		line = strings.TrimSpace(line)
		if line == "" && !ended {
			end = len(text) - len(rest)
			continue
		}
		if !strings.HasPrefix(line, "//") {
			ended = true
		}
		if !inBlock && constraint.IsGoBuild(line) {
			if goBuild != "" {
				return nil, errors.New("multiple //go:build comments")
			}
			goBuild = line
		}
		for len(line) > 0 {
			if inBlock {
				i := strings.Index(line, "*/")
				if i < 0 {
					continue lines
				}
				inBlock = false
				line = strings.TrimSpace(line[i+2:])
				continue
			}
			if strings.HasPrefix(line, "//") {
				continue lines
			}
			if strings.HasPrefix(line, "/*") {
				inBlock = true
				line = strings.TrimSpace(line[2:])
				continue
			}
			break lines
		}
	}
	if goBuild != "" {
		x, err := constraint.Parse(goBuild)
		if err != nil {
			return nil, fmt.Errorf("parsing //go:build line: %w", err)
		}
		return x, nil
	}
	var all constraint.Expr
	for _, line := range strings.Split(text[:end], "\n") {
		line = strings.TrimSpace(line)
		if !constraint.IsPlusBuild(line) {
			continue
		}
		x, err := constraint.Parse(line)
		if err != nil {
			continue
		}
		if all == nil {
			all = x
		} else {
			all = &constraint.AndExpr{X: all, Y: x}
		}
	}
	return all, nil
}

// goUsedNames are the names a file uses from each of its imports
// (pkg.Name), by import path, each name once, in name order. They are text
// for a connection's description only: no edge depends on them. A file that
// does not parse whole gives none.
func goUsedNames(file, text string) map[string][]string {
	f, err := parser.ParseFile(token.NewFileSet(), file, text, 0)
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
	// Imports belong to the file scope. The parser resolves declarations
	// within the file but leaves references to imported packages unresolved.
	unresolved := make(map[*ast.Ident]bool, len(f.Unresolved))
	for _, name := range f.Unresolved {
		unresolved[name] = true
	}
	seen := map[string]map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); ok && unresolved[x] {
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
