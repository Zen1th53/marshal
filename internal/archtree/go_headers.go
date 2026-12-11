package archtree

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
)

// VisitGoHeaders reads build constraints from regular working-tree Go files.
// It samples only the leading bytes and returns the number of eligible
// files it could not read or whose constraints it could not parse.
func VisitGoHeaders(ctx context.Context, root string, include func(string) bool, visit func(path, expression string)) (int, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	names, _, err := workingFiles(ctx, dir)
	if err != nil {
		return 0, err
	}
	slices.Sort(names)
	walk := &workingDirs{root: dir}
	defer walk.close()
	const headerLimit = 32 << 10
	header := make([]byte, headerLimit)
	unread := 0
	for _, path := range slices.Compact(names) {
		if err := ctx.Err(); err != nil {
			return unread, err
		}
		if !strings.HasSuffix(path, ".go") || !include(path) {
			continue
		}
		info, err := walk.lstat(path)
		if err != nil {
			unread++
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		f, err := openWorkingFile(walk, path, info)
		if err != nil {
			unread++
			continue
		}
		n, err := io.ReadFull(f, header)
		_ = f.Close()
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			unread++
			continue
		}
		source := string(header[:n])
		if n == headerLimit {
			// Leave out any partial line at the end of the prefix.
			source = source[:strings.LastIndexByte(source, '\n')+1]
		}
		expr, err := archconform.GoHeaderConstraint(source)
		if err != nil {
			unread++
		} else if expr != nil {
			visit(path, expr.String())
		} else if n == headerLimit && !strings.Contains(source, "\npackage ") && !strings.HasPrefix(source, "package ") {
			unread++
		}
	}
	return unread, ctx.Err()
}
