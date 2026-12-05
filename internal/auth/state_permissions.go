package auth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// RestoreStatePermissions tightens the owned state directory and its SQLite
// files. All file operations use the checked directory descriptor.
func RestoreStatePermissions(path string) (changed bool, err error) {
	path = filepath.Clean(path)
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	uid := uint32(os.Geteuid())
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || stat.Uid != uid {
		return false, errLocalOwnerRefused
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, fmt.Errorf("open Marshal's state folder: %w", err)
	}
	dir := os.NewFile(uintptr(fd), path)
	defer dir.Close()
	current, err := dir.Stat()
	if err != nil {
		return false, err
	}
	stat, ok = current.Sys().(*syscall.Stat_t)
	if !ok || !os.SameFile(info, current) || stat.Uid != uid {
		return false, errLocalOwnerRefused
	}
	if mode := current.Mode().Perm(); mode&0o077 != 0 {
		if err := dir.Chmod(0o700); err != nil {
			return false, &StateFolderModeError{Path: path, Mode: mode}
		}
		changed = true
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return changed, err
	}
	for _, name := range names {
		if !strings.HasPrefix(name, "state.db") {
			continue
		}
		repaired, err := restoreStateFilePermissions(fd, name, uid)
		if err != nil {
			return changed, fmt.Errorf("could not secure Marshal's state file %s: %w", name, err)
		}
		changed = changed || repaired
	}
	return changed, nil
}

func restoreStateFilePermissions(dir int, name string, uid uint32) (bool, error) {
	var stat unix.Stat_t
	if err := unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		// SQLite can remove a journal or sidecar after the directory read.
		return false, ignoreMissingStateFile(err)
	}
	if err := checkStateFileOwner(&stat, uid); err != nil {
		return false, err
	}
	if stat.Mode&0o077 == 0 {
		return false, nil
	}
	// Avoid opening the database: closing a separate descriptor can release
	// SQLite's process-wide file locks. Older kernels lack no-follow chmod.
	err := unix.Fchmodat(dir, name, 0o600, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.EOPNOTSUPP) {
		err = chmodStateFileDescriptor(dir, name, uid)
	}
	return err == nil, ignoreMissingStateFile(err)
}

func chmodStateFileDescriptor(dir int, name string, uid uint32) error {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if err := checkStateFileOwner(&stat, uid); err != nil {
		return err
	}
	return unix.Fchmod(fd, 0o600)
}

func checkStateFileOwner(stat *unix.Stat_t, uid uint32) error {
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 || stat.Uid != uid {
		return errLocalOwnerRefused
	}
	return nil
}

func ignoreMissingStateFile(err error) error {
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}
