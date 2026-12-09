package execution

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// workspaceDir is one open directory on the path of the entry being read.
type workspaceDir struct {
	path string
	root *os.Root
}

// dirRoot returns an open handle for dir, a slash-free-relative directory in
// the workspace. Resolving every file name from the workspace root costs one
// openat per path component on each call (kernel-side on Linux, but in user
// space on macOS); on a large repository that was nearly all of the scan
// time. The scan visits paths in sorted order, so a stack of the directories
// on the current path opens each directory once. Handles stay inside the
// workspace root because each is opened from its parent's os.Root.
func (s *workspaceFiles) dirRoot(dir string) (*os.Root, error) {
	if dir == "." {
		return s.root, nil
	}
	for len(s.dirs) > 0 {
		top := s.dirs[len(s.dirs)-1]
		if top.path == dir {
			return top.root, nil
		}
		if strings.HasPrefix(dir, top.path+string(filepath.Separator)) {
			break
		}
		_ = top.root.Close()
		s.dirs = s.dirs[:len(s.dirs)-1]
	}
	parent, rel := s.root, dir
	if len(s.dirs) > 0 {
		top := s.dirs[len(s.dirs)-1]
		parent, rel = top.root, dir[len(top.path)+1:]
	}
	opened := dir[:len(dir)-len(rel)]
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		next, err := parent.OpenRoot(name)
		if err != nil {
			return nil, workspacePathError(err, opened+name)
		}
		opened += name
		s.dirOpens++
		s.dirs = append(s.dirs, workspaceDir{path: opened, root: next})
		opened += string(filepath.Separator)
		parent = next
	}
	return parent, nil
}

func (s *workspaceFiles) closeDirs() {
	for _, d := range s.dirs {
		_ = d.root.Close()
	}
	s.dirs = nil
}

func (s *workspaceFiles) lstat(path string) (os.FileInfo, error) {
	dir, err := s.dirRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	info, err := dir.Lstat(filepath.Base(path))
	return info, workspacePathError(err, path)
}

func (s *workspaceFiles) openFile(path string, flag int) (*os.File, error) {
	dir, err := s.dirRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	f, err := dir.OpenFile(filepath.Base(path), flag, 0)
	return f, workspacePathError(err, path)
}

func (s *workspaceFiles) readlink(path string) (string, error) {
	dir, err := s.dirRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	target, err := dir.Readlink(filepath.Base(path))
	return target, workspacePathError(err, path)
}

// workspacePathError names the workspace-relative path, not the base name a
// directory handle saw.
func workspacePathError(err error, path string) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		pathErr.Path = path
	}
	return err
}
