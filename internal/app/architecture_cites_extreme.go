//go:build !governed

package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/store"
)

// verifyArchitectureCites resolves every file-line citation in a final
// architecture review against the reviewed workspace: the file must be a
// regular file inside it (not reached through a link) and every cited line
// must exist. A cite that does not resolve refuses the review; its shape
// alone never counts as evidence.
func verifyArchitectureCites(workspace string, refs [][]string) error {
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return fmt.Errorf("architecture review: the reviewed workspace cannot be read: %w", err)
	}
	lines := map[string]int{}
	for _, list := range refs {
		for _, ref := range list {
			file, _, end, ok := store.ArchitectureFileCite(ref)
			if !ok {
				continue
			}
			count, seen := lines[file]
			if !seen {
				if count, err = architectureCiteLines(root, file); err != nil {
					return fmt.Errorf("architecture review cites %s, which is not in the reviewed source: %w", ref, err)
				}
				lines[file] = count
			}
			if end > count {
				return fmt.Errorf("architecture review cites %s, but %s has %d lines", ref, file, count)
			}
		}
	}
	return nil
}

func architectureCiteLines(root, file string) (int, error) {
	path := filepath.Join(root, filepath.FromSlash(file))
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return 0, err
	}
	if resolved != path {
		return 0, errors.New("the path goes through a link")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fs.ErrInvalid
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if len(data) == 0 {
		return 0, nil
	}
	count := bytes.Count(data, []byte("\n"))
	if !strings.HasSuffix(string(data[len(data)-1:]), "\n") {
		count++
	}
	return count, nil
}
