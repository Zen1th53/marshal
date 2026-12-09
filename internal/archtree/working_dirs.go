package archtree

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
)

// workingFS is how a scan reaches working-tree paths: rootFS resolves each
// path from the repository root, workingDirs keeps the directories of the
// current path open.
type workingFS interface {
	lstat(rel string) (fs.FileInfo, error)
	open(rel string) (*os.File, error)
	readlink(rel string) (string, error)
}

type rootFS struct{ root *os.Root }

func (r rootFS) lstat(rel string) (fs.FileInfo, error) { return LstatWorkingPath(r.root, rel) }
func (r rootFS) open(rel string) (*os.File, error)     { return openWorkingPath(r.root, rel) }
func (r rootFS) readlink(rel string) (string, error)   { return readWorkingLink(r.root, rel) }

// workingDirs opens each directory once for a run of paths that share it.
// Resolving every path from the root checked and opened every parent again
// for each file, which on a repository of tens of thousands of files was
// most of an architecture scan (and made the owner's Accept time out). The
// same rules hold: a parent that is a symlink or not a directory is refused,
// and a directory swapped after its check is refused because the opened
// directory must be the one that was checked.
type workingDirs struct {
	root  *os.Root
	stack []workingDir
	opens int
}

type workingDir struct {
	path string
	root *os.Root
}

func (d *workingDirs) close() {
	for _, entry := range d.stack {
		_ = entry.root.Close()
	}
	d.stack = nil
}

func (d *workingDirs) dir(rel, dir string) (*os.Root, error) {
	if dir == "." {
		return d.root, nil
	}
	for len(d.stack) > 0 {
		top := d.stack[len(d.stack)-1]
		if top.path == dir {
			return top.root, nil
		}
		if strings.HasPrefix(dir, top.path+"/") {
			break
		}
		_ = top.root.Close()
		d.stack = d.stack[:len(d.stack)-1]
	}
	parent, rest, opened := d.root, dir, ""
	if len(d.stack) > 0 {
		top := d.stack[len(d.stack)-1]
		parent, rest, opened = top.root, dir[len(top.path)+1:], top.path+"/"
	}
	for _, name := range strings.Split(rest, "/") {
		info, err := parent.Lstat(name)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, &fs.PathError{Op: "lstat", Path: rel, Err: errSymlinkParent}
		}
		if !info.IsDir() {
			return nil, &fs.PathError{Op: "lstat", Path: rel, Err: errNonDirectoryParent}
		}
		next, err := parent.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		if current, err := next.Stat("."); err != nil || !os.SameFile(info, current) {
			_ = next.Close()
			return nil, &fs.PathError{Op: "lstat", Path: rel, Err: errSymlinkParent}
		}
		opened += name
		d.opens++
		d.stack = append(d.stack, workingDir{path: opened, root: next})
		opened += "/"
		parent = next
	}
	return parent, nil
}

func (d *workingDirs) parent(rel string) (*os.Root, string, error) {
	if !fs.ValidPath(rel) || rel == "." {
		return nil, "", &fs.PathError{Op: "lstat", Path: rel, Err: errInvalidWorkingPath}
	}
	dir, err := d.dir(rel, path.Dir(rel))
	if err != nil {
		return nil, "", err
	}
	return dir, path.Base(rel), nil
}

func (d *workingDirs) lstat(rel string) (fs.FileInfo, error) {
	dir, name, err := d.parent(rel)
	if err != nil {
		return nil, err
	}
	return dir.Lstat(name)
}

func (d *workingDirs) open(rel string) (*os.File, error) {
	dir, name, err := d.parent(rel)
	if err != nil {
		return nil, err
	}
	// NONBLOCK keeps a replacement FIFO from blocking before the opened
	// file is compared with the regular file seen by Lstat.
	return dir.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func (d *workingDirs) readlink(rel string) (string, error) {
	dir, name, err := d.parent(rel)
	if err != nil {
		return "", err
	}
	target, err := dir.Readlink(name)
	if err == nil && len(target) > ByteLimit {
		return "", errors.New(LargerThan(ByteLimit))
	}
	return target, err
}
