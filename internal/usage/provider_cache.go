package usage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const maxProviderCacheBytes = 1 << 20

// Open and verify the directory itself, then use its descriptor for all
// entry operations, even if the directory's name is replaced.
func openProviderCache(path string, create bool) (*os.File, error) {
	if create {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(fd), path)
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		dir.Close()
		return nil, err
	}
	if int(info.Uid) != os.Geteuid() || info.Mode&0o077 != 0 {
		dir.Close()
		return nil, errors.New("provider cache directory is not private")
	}
	return dir, nil
}

func openProviderCacheEntry(dir *os.File, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		f.Close()
		return nil, err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFREG || int(info.Uid) != os.Geteuid() || info.Mode&0o077 != 0 || info.Nlink != 1 {
		f.Close()
		return nil, errors.New("provider cache entry is not a private regular file")
	}
	return f, nil
}

func readProviderCacheEntry(dir *os.File, name string) ([]byte, error) {
	f, err := openProviderCacheEntry(dir, name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxProviderCacheBytes+1))
	if len(data) > maxProviderCacheBytes {
		return nil, errors.New("provider cache entry is too large")
	}
	return data, err
}

func writeProviderCache(path string, data []byte) error {
	dir, err := openProviderCache(filepath.Dir(path), true)
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeProviderCacheEntry(dir, filepath.Base(path), data)
}

func writeProviderCacheEntry(dir *os.File, name string, data []byte) error {
	if len(data) > maxProviderCacheBytes {
		return errors.New("provider cache entry is too large")
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	temp := ".quota-" + hex.EncodeToString(random[:])
	f, err := openProviderCacheEntry(dir, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return err
	}
	fd := int(dir.Fd())
	defer unix.Unlinkat(fd, temp, 0)
	_, writeErr := f.Write(data)
	if err := f.Close(); err != nil || writeErr != nil {
		return errors.Join(writeErr, err)
	}
	return unix.Renameat(fd, temp, fd, name)
}
