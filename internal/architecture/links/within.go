package links

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/links/within"
)

// Within finds what the parts of one Go package use of each other. owner names the
// part of each file. Only folders whose files belong to several parts are read; split
// tells whether there is one.
func Within(ctx context.Context, owner map[string]string, read Reader) (uses []Use, split bool, err error) {
	folders, parts := map[string][]string{}, map[string]string{}
	divided := map[string]bool{}
	for p, part := range owner {
		if !strings.HasSuffix(p, ".go") || ignored(p) {
			continue
		}
		dir := path.Dir(p)
		folders[dir] = append(folders[dir], p)
		if first, ok := parts[dir]; ok && first != part {
			divided[dir] = true
		}
		parts[dir] = part
	}
	var asked []string
	for dir := range divided {
		asked = append(asked, folders[dir]...)
	}
	if len(asked) == 0 {
		return nil, false, ctx.Err()
	}
	slices.Sort(asked)
	code := map[string]map[string][]byte{}
	if err := read(ctx, asked, func(p string, data []byte, problem string) {
		if problem != "" {
			return // Read has told it
		}
		dir := path.Dir(p)
		if code[dir] == nil {
			code[dir] = map[string][]byte{}
		}
		code[dir][p] = slices.Clone(data)
	}); err != nil {
		return nil, true, err
	}
	for _, p := range asked {
		dir := path.Dir(p)
		if code[dir] == nil {
			continue
		}
		found, err := within.Read(ctx, code[dir])
		if err != nil {
			return nil, true, err
		}
		delete(code, dir)
		for _, u := range found {
			if slices.ContainsFunc(u.To, func(to string) bool { return owner[to] != owner[u.From] }) {
				uses = append(uses, Use{From: u.From, Line: u.Line, Name: u.Name, To: u.To, Package: true})
			}
		}
	}
	return uses, true, nil
}
