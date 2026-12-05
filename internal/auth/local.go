package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
)

// LocalPrincipal is a value identity, separate from agent/token principals.
// Its fields and context key are private; command text cannot construct it.
type LocalPrincipal struct {
	uid     uint32
	project string
}

func (p LocalPrincipal) ID() string        { return fmt.Sprintf("local-uid:%d", p.uid) }
func (p LocalPrincipal) ProjectID() string { return p.project }

type localKey struct{}

var errLocalOwnerRefused = errors.New("local state owner authentication refused")

// StateFolderModeError identifies an owned state directory with nonprivate permissions.
type StateFolderModeError struct {
	Path string
	Mode os.FileMode
}

func (e *StateFolderModeError) Error() string {
	return fmt.Sprintf("Marshal's state folder %s is mode %04o; it must be 0700. Run: chmod 700 %s", e.Path, e.Mode, e.Path)
}

// LocalOwner is a trusted in-process composition operation, never a protocol
// handler. UID ownership authenticates the account, not a human subprocess.
func LocalOwner(stateDir, project string) (LocalPrincipal, error) {
	info, err := os.Lstat(stateDir)
	if err != nil {
		return LocalPrincipal{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || st.Uid != uint32(os.Geteuid()) || project == "" {
		return LocalPrincipal{}, errLocalOwnerRefused
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 {
		return LocalPrincipal{}, &StateFolderModeError{Path: stateDir, Mode: mode}
	}
	return LocalPrincipal{uid: st.Uid, project: project}, nil
}
func (p LocalPrincipal) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, localKey{}, p)
}
func LocalFromContext(ctx context.Context) (LocalPrincipal, bool) {
	p, ok := ctx.Value(localKey{}).(LocalPrincipal)
	return p, ok
}
