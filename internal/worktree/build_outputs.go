package worktree

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// BuildOutputs returns the paths among untracked (relative to dir) that are
// compiled executables a build left behind: a regular file with an execute
// bit and a native executable header, outside the task's declared files. A
// file the task declares is the task's own work and is never returned. The
// caller decides what to do with them; nothing is changed here.
func BuildOutputs(dir string, untracked, declared []string) []string {
	var found []string
	for _, rel := range untracked {
		if rel == "" || filepath.IsAbs(rel) || insideDeclared(rel, declared) {
			continue
		}
		if isNativeExecutable(filepath.Join(dir, filepath.FromSlash(rel))) {
			found = append(found, rel)
		}
	}
	return found
}

func insideDeclared(rel string, declared []string) bool {
	for _, scope := range declared {
		scope = strings.TrimSuffix(scope, "/")
		if scope != "" && (rel == scope || strings.HasPrefix(rel, scope+"/")) {
			return true
		}
	}
	return false
}

func isNativeExecutable(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	switch magic {
	case [4]byte{0x7f, 'E', 'L', 'F'},
		[4]byte{0xfe, 0xed, 0xfa, 0xce}, [4]byte{0xfe, 0xed, 0xfa, 0xcf},
		[4]byte{0xce, 0xfa, 0xed, 0xfe}, [4]byte{0xcf, 0xfa, 0xed, 0xfe},
		[4]byte{0xca, 0xfe, 0xba, 0xbe}:
		return true
	}
	return magic[0] == 'M' && magic[1] == 'Z'
}

// RemoveBuildOutputs deletes the given build outputs from dir and returns
// the ones it removed.
func RemoveBuildOutputs(dir string, paths []string) []string {
	var removed []string
	for _, rel := range paths {
		if os.Remove(filepath.Join(dir, filepath.FromSlash(rel))) == nil {
			removed = append(removed, rel)
		}
	}
	return removed
}
