package links

import (
	"context"
	"crypto/sha256"
	"path"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/links/python"
	"github.com/Zen1th53/marshal/internal/architecture/links/script"
)

// Reads reports whether it is read what a file uses.
func Reads(p string) bool {
	return strings.HasSuffix(p, ".go") || script.Reads(p) || python.Reads(p)
}

// UsesNothing reports whether files of this kind never use the project's code, so
// that nothing about them has to be read.
func UsesNothing(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".css", ".scss", ".less", ".sql", ".graphql":
		return true
	}
	return false
}

// Read finds the uses between the files among paths, language by language.
func Read(ctx context.Context, paths []string, read Reader) ([]Use, []Problem, error) {
	var c Cache
	return c.Read(ctx, paths, read)
}

// Cache keeps only the last scan of each file. Resolution always runs against
// the current file list because even an unchanged import can change targets.
type Cache struct {
	goFiles map[string]entry[goScan]
	scripts map[string]entry[script.Scan]
	modules map[string]entry[python.Scan]
}

type entry[T any] struct {
	sum  [32]byte
	scan T
}

func reuse[T any](cache *map[string]entry[T], parse func(string, []byte) T) func(string, []byte) T {
	old := *cache
	next := make(map[string]entry[T], len(old))
	*cache = next
	return func(file string, data []byte) T {
		sum := sha256.Sum256(data)
		e, ok := old[file]
		if !ok || e.sum != sum {
			e = entry[T]{sum, parse(file, data)}
		}
		next[file] = e
		return e.scan
	}
}

// Read reuses unchanged syntax. Only one caller may update a cache at once.
func (c *Cache) Read(ctx context.Context, paths []string, read Reader) ([]Use, []Problem, error) {
	uses, problems, err := readGo(ctx, paths, read, reuse(&c.goFiles, scanGo))
	if err != nil {
		return nil, nil, err
	}
	scripts, unclear, err := script.Read(ctx, paths, script.Reader(read), reuse(&c.scripts, script.Parse))
	if err != nil {
		return nil, nil, err
	}
	for _, u := range scripts {
		uses = append(uses, Use{From: u.From, Line: u.Line, Name: u.Name, To: []string{u.To}})
	}
	for _, p := range unclear {
		problems = append(problems, Problem(p))
	}
	pythons, unknown, err := python.Read(ctx, paths, python.Reader(read), reuse(&c.modules, python.Parse))
	if err != nil {
		return nil, nil, err
	}
	for _, u := range pythons {
		uses = append(uses, Use{From: u.From, Line: u.Line, Name: u.Name, To: []string{u.To}})
	}
	for _, p := range unknown {
		problems = append(problems, Problem(p))
	}
	return uses, problems, nil
}

// Related reports resolved imports in the language of the requested file.
// Go package imports are already in the index.
func Related(ctx context.Context, file string, paths []string, read Reader, emit func(from, to string, line int)) error {
	switch {
	case script.Reads(file):
		uses, _, err := script.Read(ctx, paths, read, script.Parse)
		for _, u := range uses {
			emit(u.From, u.To, u.Line)
		}
		return err
	case python.Reads(file) || path.Ext(file) == ".pyi":
		uses, _, err := python.Read(ctx, paths, read, python.Parse)
		for _, u := range uses {
			emit(u.From, u.To, u.Line)
		}
		return err
	}
	return nil
}
