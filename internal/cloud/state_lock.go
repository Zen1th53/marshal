package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func openStateLock(path string, flags int) (*os.File, error) {
	fd, err := syscall.Open(path, flags|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, fmt.Errorf("%w: lock file unavailable", ErrState)
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		f.Close()
		return nil, fmt.Errorf("%w: lock file must be regular and 0600", ErrState)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, ErrState
	}
	return f, nil
}

func withStateLock(ctx context.Context, root, endpoint, installationID, lockID string, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if endpoint == "" || len(endpoint) > 2048 || strings.ContainsAny(endpoint, "@?#") || installationID == "" || len(installationID) > 256 {
		return ErrState
	}
	// Keep the same lock path as older clients that can share machine state.
	key, _ := json.Marshal(struct {
		Endpoint       string `json:"endpoint"`
		InstallationID string `json:"installation_id"`
		SessionID      string `json:"session_id"`
	}{endpoint, installationID, lockID})
	sum := sha256.Sum256(key)
	dir := filepath.Join(root, "entitlement_requests")
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".json.lock")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("%w: lock directory unavailable", ErrState)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return ErrState
	}
	f, err := openStateLock(path, syscall.O_CREAT|syscall.O_RDWR)
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrState
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}
