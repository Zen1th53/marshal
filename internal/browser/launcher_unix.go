//go:build unix

package browser

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// writeLauncher writes link's page and returns its path.
func writeLauncher(link string) (string, error) {
	dir, err := openLauncherDir(true)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	sweepLocked(dir, olderThan(launcherLifetime))
	for _, name := range launcherPages {
		fd, err := unix.Openat(int(dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", errNoLauncher
		}
		page := os.NewFile(uintptr(fd), name)
		_, err = page.WriteString(launcherPage(link))
		if closed := page.Close(); err == nil {
			err = closed
		}
		if err != nil {
			_ = unix.Unlinkat(int(dir.Fd()), name, 0)
			return "", errNoLauncher
		}
		return filepath.Join(dir.Name(), name), nil
	}
	return "", errNoLauncher
}

// launcherReady reports whether a page can be kept private here.
func launcherReady() bool {
	dir, err := openLauncherDir(true)
	if err != nil {
		return false
	}
	return dir.Close() == nil
}

// removeLaunchers removes the pages remove chooses. It creates nothing.
func removeLaunchers(remove func(page string, age time.Duration) bool) {
	dir, err := openLauncherDir(false)
	if err != nil {
		return
	}
	defer dir.Close()
	sweepLocked(dir, remove)
}

func sweepLocked(dir *os.File, remove func(page string, age time.Duration) bool) {
	for _, name := range launcherPages {
		page, age, err := readLauncher(dir, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		// Only this user can write here, so anything else under one of these
		// names is a leftover too. Unlinkat leaves a link's target alone.
		if err != nil || remove(page, age) {
			_ = unix.Unlinkat(int(dir.Fd()), name, 0)
		}
	}
}

func readLauncher(dir *os.File, name string) (string, time.Duration, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", 0, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, errNoLauncher
	}
	data, err := io.ReadAll(io.LimitReader(file, maxLauncherBytes))
	return string(data), time.Since(info.ModTime()), err
}

// openLauncherDir opens the pages' folder, locked against other Marshal
// processes until it is closed. The browser finds the page by its path, so no
// other user may be able to read the folder or put another in its place.
func openLauncherDir(create bool) (*os.File, error) {
	path, err := launcherDir()
	if err != nil {
		return nil, err
	}
	if create {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, errNoLauncher
		}
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, errNoLauncher
	}
	for at := parent; ; at = filepath.Dir(at) {
		if !safeAncestor(at) {
			return nil, errNoLauncher
		}
		if at == filepath.Dir(at) {
			break
		}
	}
	path = filepath.Join(parent, filepath.Base(path))
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errNoLauncher
	}
	dir := os.NewFile(uintptr(fd), path)
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || int(info.Uid) != os.Geteuid() || info.Mode&0o077 != 0 || lock(fd) != nil {
		dir.Close()
		return nil, errNoLauncher
	}
	return dir, nil
}

// safeAncestor reports whether only this user or root can rename what is in
// the folder at path; in a shared sticky folder each user can rename only their
// own.
func safeAncestor(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && (owner.Uid == 0 || int(owner.Uid) == os.Geteuid()) &&
		(info.Mode().Perm()&0o022 == 0 || info.Mode()&os.ModeSticky != 0)
}

// lock waits for the few file operations another process may be doing, but not
// for a process that is stopped in the middle of them.
func lock(fd int) error {
	for wait := 0; ; wait++ {
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil || wait == 50 {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}
