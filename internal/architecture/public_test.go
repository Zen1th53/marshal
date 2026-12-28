//go:build external

package architecture

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture/create"
	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/links"
)

type site struct {
	file, name string
	line       int
}

// Sources maps each checked file to the last line covered by the sample.
type reference struct {
	edges                    map[[2]string]int
	defs, calls, identifiers map[site]bool
	sources                  map[string]int
	goDirs                   map[string]string
	owners                   map[[2]string]string
}

func oracle(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	c := exec.CommandContext(t.Context(), args[0], args[1:]...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=auto", "CGO_ENABLED=0")
	var stderr bytes.Buffer
	c.Stderr = &stderr
	data, err := c.Output()
	if err != nil {
		t.Fatal(args[0], err, stderr.String())
	}
	return data
}

// Only active files in the main module participate in the import comparison.
// go list supplies package identities, the AST supplies per-file sites.
func (r reference) goSource(t *testing.T, dir string) {
	d := json.NewDecoder(bytes.NewReader(oracle(t, dir, "go", "list", "-e", "-deps", "-json", "-mod=readonly", "./...")))
	type pkg struct {
		Dir, ImportPath                    string
		GoFiles, TestGoFiles, XTestGoFiles []string
		Module                             *struct{ Main bool }
	}
	var all []pkg
	for d.More() {
		var p pkg
		if err := d.Decode(&p); err != nil {
			t.Fatal(err)
		}
		if p.Module != nil && p.Module.Main {
			p.Dir = filepath.ToSlash(must(filepath.Rel(dir, p.Dir)))
			r.goDirs[p.ImportPath] = p.Dir
			all = append(all, p)
		}
	}
	if len(all) == 0 {
		t.Fatal("no main packages")
	}
	for _, p := range all {
		for _, base := range append(append(p.GoFiles, p.TestGoFiles...), p.XTestGoFiles...) {
			file := path.Join(p.Dir, base)
			set := token.NewFileSet()
			f := must(parser.ParseFile(set, filepath.Join(dir, file), nil, parser.ParseComments))
			line := func(n ast.Node) int { return set.PositionFor(n.Pos(), false).Line }
			r.sources[file] = 1 << 30
			for _, imp := range f.Imports {
				if target, ok := r.goDirs[must(strconv.Unquote(imp.Path.Value))]; ok {
					r.edges[[2]string{file, target}] = 0
				}
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok {
					start := line(fn)
					if fn.Doc != nil {
						start = line(fn.Doc)
					}
					r.defs[site{file, fn.Name.Name, start}] = true
				}
			}
			if !strings.HasSuffix(file, "_test.go") {
				for name := range f.Scope.Objects {
					r.owners[[2]string{p.Dir, name}] = file
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					r.identifiers[site{file, id.Name, line(id)}] = true
				}
				if c, ok := n.(*ast.CallExpr); ok {
					fun := c.Fun
					switch x := fun.(type) {
					case *ast.IndexExpr:
						fun = x.X
					case *ast.IndexListExpr:
						fun = x.X
					}
					if s, ok := fun.(*ast.SelectorExpr); ok {
						fun = s.Sel
					}
					if id, ok := fun.(*ast.Ident); ok {
						r.calls[site{file, id.Name, line(id)}] = true
					}
				}
				return true
			})
		}
	}
}

func (r reference) sample(t *testing.T, dir, repo string) {
	var file string
	for _, row := range strings.Split(strings.TrimSpace(string(must(os.ReadFile("testdata/public/"+repo)))), "\n") {
		f := strings.Fields(row)
		if len(f) == 1 {
			file = f[0]
			continue
		}
		line := must(strconv.Atoi(f[0]))
		if len(f) == 3 {
			m := r.defs
			if f[1] == "call" {
				m = r.calls
			}
			m[site{file, f[2], line}] = true
			continue
		}
		target := path.Join(path.Dir(file), f[1])
		if _, err := os.Stat(filepath.Join(dir, target)); err != nil {
			t.Fatal(err)
		}
		r.sources[file] = max(r.sources[file], line)
		r.edges[[2]string{file, target}] = line
	}
	if len(r.edges) < 40 {
		t.Fatal("short sample")
	}
}

func (r reference) python(t *testing.T, dir string) {
	d := json.NewDecoder(bytes.NewReader(oracle(t, dir, "python3", "-I", must(filepath.Abs("testdata/public/flask.py")))))
	for d.More() {
		var row [4]string
		if err := d.Decode(&row); err != nil {
			t.Fatal(err)
		}
		s := site{row[1], row[2], must(strconv.Atoi(row[3]))}
		switch row[0] {
		case "link":
			r.edges[[2]string{s.file, s.name}] = s.line
		case "def":
			r.defs[s] = true
		case "call":
			r.calls[s] = true
		}
	}
}

func measure(run func()) string {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	run()
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	return fmt.Sprintf("%.3fs %.1fMiB allocated", elapsed.Seconds(), float64(after.TotalAlloc-before.TotalAlloc)/(1<<20))
}

// MARSHAL_PUBLIC holds clean, pinned shallow checkouts. Work on disposable
// copies so the edit and the offline package listing cannot change them.
func TestPublicMap(t *testing.T) {
	root := os.Getenv("MARSHAL_PUBLIC")
	if root == "" {
		t.Skip("set MARSHAL_PUBLIC to the checkout directory")
	}
	for _, repo := range []string{"mux", "chi", "hugo", "flask", "core", "svelte"} {
		t.Run(repo, func(t *testing.T) {
			dir := must(filepath.EvalSymlinks(t.TempDir()))
			src := filepath.Join(root, repo)
			tracked := strings.Split(strings.TrimSuffix(string(oracle(t, src, "git", "ls-files", "-z")), "\x00"), "\x00")
			var expected []string
			for _, file := range tracked {
				if files.Hidden(file) || !must(os.Lstat(filepath.Join(src, file))).Mode().IsRegular() {
					continue
				}
				expected = append(expected, file)
				dst := filepath.Join(dir, file)
				if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dst, must(os.ReadFile(filepath.Join(src, file))), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p := must(New().Open(Needs{Folder: dir, Keep: t.TempDir()}))
			defer p.Close()
			ctx := t.Context()
			var paths []string
			var uses []links.Use
			var problems []links.Problem
			build := func() {
				tree := must(files.Folder(ctx, dir))
				paths = nil
				for _, f := range tree.Files {
					paths = append(paths, f.Path)
				}
				var err error
				uses, problems, err = p.scans.Read(ctx, paths, tree.Each)
				if err != nil {
					t.Fatal(err)
				}
			}
			index := func() { must(p.index.Refresh(ctx, nil)) }
			first := measure(build)
			cold := measure(index)
			initial := uses
			if !slices.Equal(paths, expected) {
				t.Fatal("initial file list differs from tracked regular files")
			}
			edit := map[string]string{
				"mux": "mux.go", "chi": "chi.go", "hugo": "main.go",
				"core":   "packages/reactivity/src/index.ts",
				"svelte": "packages/svelte/src/internal/client/index.js",
				"flask":  "src/flask/app.py",
			}[repo]
			file := filepath.Join(dir, edit)
			if err := os.WriteFile(file, append(must(os.ReadFile(file)), '\n'), 0600); err != nil {
				t.Fatal(err)
			}
			again := measure(build)
			warm := measure(index)
			if !slices.Equal(paths, expected) || !reflect.DeepEqual(initial, uses) {
				t.Fatal("appending a newline changed files or links")
			}
			// Give each file its own part to expose even links within a folder.
			parts := make([]create.Part, len(paths))
			for i, file := range paths {
				parts[i] = create.Part{ID: strconv.Itoa(i), Files: []string{file}}
			}
			edges := make([]create.Use, len(uses))
			for i, u := range uses {
				edges[i] = create.Use{From: u.From, To: u.To, Name: u.Name}
			}
			drawn := create.Lines(parts, edges)
			t.Logf("drawn file pairs=%d", len(drawn))
			t.Logf("tracked=%d mapped=%d warnings=%d map %s / %s index %s / %s", len(tracked), len(paths), len(problems), first, again, cold, warm)
			r := reference{
				edges: map[[2]string]int{}, defs: map[site]bool{}, calls: map[site]bool{}, identifiers: map[site]bool{},
				sources: map[string]int{}, goDirs: map[string]string{}, owners: map[[2]string]string{},
			}
			switch repo {
			case "flask":
				r.python(t, dir)
				for _, file := range paths {
					if strings.HasPrefix(file, "src/flask/") && strings.HasSuffix(file, ".py") {
						r.sources[file] = 1 << 30
					}
				}
			case "core", "svelte":
				r.sample(t, dir, repo)
			default:
				r.goSource(t, dir)
			}
			pairs := map[[2]string]bool{}
			for _, l := range drawn {
				pairs[[2]string{paths[must(strconv.Atoi(l.From))], paths[must(strconv.Atoi(l.To))]}] = true
			}
			for _, u := range uses {
				for _, to := range u.To {
					if !pairs[[2]string{u.From, to}] {
						t.Errorf("lost map edge %s to %s", u.From, to)
					}
				}
			}
			r.check(t, p, uses)
		})
	}
}

func (r reference) check(t *testing.T, p *Project, uses []links.Use) {
	var right, extra, wrong, misdirected int
	found := map[[2]string]bool{}
	for _, u := range uses {
		if limit, ok := r.sources[u.From]; !ok || u.Line > limit {
			continue
		}
		if len(r.goDirs) > 0 {
			if _, packageImport := r.goDirs[u.Name]; !packageImport {
				_, name, _ := strings.Cut(u.Name, ".")
				if !r.identifiers[site{u.From, name, u.Line}] {
					wrong++
					t.Log("wrong use", u.From, u.Name, u.Line)
				}
			}
		}
		for _, to := range u.To {
			if len(r.goDirs) > 0 {
				dir := path.Dir(to)
				if _, name, ok := strings.Cut(u.Name, "."); ok && r.goDirs[u.Name] == "" {
					if owner := r.owners[[2]string{dir, name}]; owner != "" && owner != to && r.sources[to] != 0 {
						misdirected++
						t.Log("wrong target", u.From, u.Name, to, owner)
					}
				}
				to = dir
			}
			key := [2]string{u.From, to}
			if found[key] {
				continue
			}
			found[key] = true
			if at, ok := r.edges[key]; !ok {
				extra++
				t.Log("extra", key)
			} else {
				right++
				if at != 0 && at != u.Line {
					wrong++
					t.Log("wrong line", key, u.Line, at)
				}
				delete(r.edges, key)
			}
		}
	}
	for key := range r.edges {
		t.Log("missing", key)
	}
	defs := map[site]bool{}
	names := map[[2]string]bool{}
	for _, s := range must(p.index.Symbols(t.Context())) {
		if s.Kind == "method" || s.Kind == "test" || s.Kind == "function" {
			_, name, ok := strings.Cut(s.Name, ".")
			if !ok {
				name = s.Name
			}
			defs[site{s.File, name, s.From}] = true
			names[[2]string{s.File, name}] = true
		}
	}
	missing := 0
	for s := range r.defs {
		if !defs[s] {
			if names[[2]string{s.file, s.name}] {
				wrong++
				t.Log("wrong definition line", s)
			}
			missing++
			t.Log("missing definition", s)
		}
	}
	// Bulk read the stored use lines. A public Uses query per identifier
	// would rescan the whole checkout thousands of times.
	db := must(sql.Open("sqlite", filepath.Join(p.keep, "index", "index.db")))
	defer db.Close()
	rows := must(db.Query("SELECT path,name,places FROM entries JOIN files ON files.id=file_id WHERE kind='use'"))
	defer rows.Close()
	calls := len(r.calls)
	for rows.Next() {
		var file, name, lines string
		if err := rows.Scan(&file, &name, &lines); err != nil {
			t.Fatal(err)
		}
		for l := range strings.SplitSeq(lines, ",") {
			delete(r.calls, site{file, name, must(strconv.Atoi(l))})
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for s := range r.calls {
		t.Log("missing call", s)
	}
	t.Logf("links=%d/%d/%d defs=%d/%d wrong lines=%d wrong targets=%d calls=%d/%d", right, len(r.edges), extra, len(r.defs)-missing, missing, wrong, misdirected, calls-len(r.calls), len(r.calls))
	if len(r.defs) == 0 || calls == 0 || len(r.edges)+extra+missing+wrong+misdirected+len(r.calls) > 0 {
		t.Error("map differs from reference")
	}
}

// BenchmarkMapRebuild profiles listing, reading and resolving separately.
// Invalidate one file in memory to leave the checkout untouched.
func BenchmarkMapRebuild(b *testing.B) {
	root := os.Getenv("MARSHAL_PUBLIC")
	if root == "" {
		b.Skip("set MARSHAL_PUBLIC to the checkout directory")
	}
	dir := filepath.Join(root, "svelte")
	var cache links.Cache
	var listing, reading time.Duration
	scan := func(edit byte) {
		start := time.Now()
		tree := must(files.Folder(b.Context(), dir))
		listing += time.Since(start)
		var paths []string
		for _, f := range tree.Files {
			paths = append(paths, f.Path)
		}
		read := func(ctx context.Context, names []string, visit func(string, []byte, string)) error {
			start := time.Now()
			var parsing time.Duration
			err := tree.Each(ctx, names, func(name string, data []byte, problem string) {
				if name == "packages/svelte/src/internal/client/index.js" {
					data = append(data, edit)
				}
				at := time.Now()
				visit(name, data, problem)
				parsing += time.Since(at)
			})
			reading += time.Since(start) - parsing
			return err
		}
		if _, _, err := cache.Read(b.Context(), paths, read); err != nil {
			b.Fatal(err)
		}
	}
	scan(' ')
	listing, reading = 0, 0
	b.ResetTimer()
	for i := range b.N {
		scan("\n "[i%2])
	}
	b.ReportMetric(float64(listing.Milliseconds())/float64(b.N), "ms/list")
	b.ReportMetric(float64(reading.Milliseconds())/float64(b.N), "ms/read")
}
