package links

import (
	"context"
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
	uses, problems, err := readGo(ctx, paths, read)
	if err != nil {
		return nil, nil, err
	}
	scripts, unclear, err := script.Read(ctx, paths, script.Reader(read))
	if err != nil {
		return nil, nil, err
	}
	for _, u := range scripts {
		uses = append(uses, Use{From: u.From, Line: u.Line, Name: u.Name, To: []string{u.To}})
	}
	for _, p := range unclear {
		problems = append(problems, Problem(p))
	}
	pythons, unknown, err := python.Read(ctx, paths, python.Reader(read))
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
