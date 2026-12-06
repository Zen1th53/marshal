//go:build darwin || linux

package archtree

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// openWorkingParent opens every directory relative to its predecessor.
// O_NOFOLLOW applies at each hop, even when a parent is replaced after
// the listing or the initial Lstat.
func openWorkingParent(root *os.Root, rel string) (*os.File, string, error) {
	if !fs.ValidPath(rel) || rel == "." {
		return nil, "", errInvalidWorkingPath
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, "", err
	}
	for {
		name, rest, more := strings.Cut(rel, "/")
		if !more {
			return dir, name, nil
		}
		fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		dir.Close()
		if err != nil {
			return nil, "", err
		}
		dir = os.NewFile(uintptr(fd), name)
		rel = rest
	}
}

func openWorkingPath(root *os.Root, rel string) (*os.File, error) {
	dir, name, err := openWorkingParent(root, rel)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	// NONBLOCK keeps a replacement FIFO from blocking before we can
	// compare the opened file with the regular file seen by Lstat.
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), rel), nil
}

func readWorkingLink(root *os.Root, rel string) (string, error) {
	dir, name, err := openWorkingParent(root, rel)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	for size := 256; size <= ByteLimit; size *= 2 {
		buf := make([]byte, size)
		n, err := unix.Readlinkat(int(dir.Fd()), name, buf)
		if err != nil {
			return "", err
		}
		if n < len(buf) {
			return string(buf[:n]), nil
		}
	}
	return "", errors.New(LargerThan(ByteLimit))
}
