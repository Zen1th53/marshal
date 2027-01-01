//go:build unix || windows

package adapters

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/Zen1th53/marshal/internal/engines/adapters/antigravity"
	"github.com/Zen1th53/marshal/internal/engines/adapters/npm"
)

func platform() string {
	system, arch := runtime.GOOS, runtime.GOARCH
	if system == "windows" {
		system = "win32"
	}
	if arch == "amd64" {
		arch = "x64"
	}
	return system + "-" + arch
}

// native skips npm wrappers and postinstall scripts. Codex keeps helper
// programs beside its executable, so the whole package stays together.
func native(a Adapter, folder string) string {
	name := a.Program
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if a.Own == "" {
		return filepath.Join(folder, name)
	}
	base := filepath.Join(folder, "node_modules", a.Own+"-"+platform())
	if a.Engine == "claude" && runtime.GOOS == "linux" {
		if _, err := os.Stat(base); os.IsNotExist(err) {
			base += "-musl"
		}
	}
	if a.Engine == "codex" {
		cpu := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
		target := map[string]string{"linux": "unknown-linux-musl", "darwin": "apple-darwin", "windows": "pc-windows-msvc"}[runtime.GOOS]
		base = filepath.Join(base, "vendor", cpu+"-"+target, "bin")
	}
	return filepath.Join(base, name)
}

func (k *Keeper) program(a Adapter) string {
	if path := k.lookPath(a.Program); path != "" || !filepath.IsAbs(k.Folder) {
		return path
	}
	path, _ := exec.LookPath(native(a, k.home(a, "program")))
	return path
}

// Install runs only on an explicit press. Recheck after locking in case
// another window finished while we waited.
func (k *Keeper) Install(ctx context.Context, engine string, say func(string)) error {
	a, ok := lookup(engine)
	if !ok {
		return errors.New("Marshal does not know this engine.")
	}
	if k.program(a) != "" {
		return nil
	}
	failed := errors.New("Marshal could not install " + a.Title + ". Try again.")
	folder := filepath.Join(k.Folder, engine)
	if !filepath.IsAbs(k.Folder) || os.MkdirAll(folder, 0700) != nil {
		return failed
	}
	say("Installing " + a.Title + "…")
	defer goesOn(func(seconds int) { say("Installing " + a.Title + ", " + strconv.Itoa(seconds) + " seconds so far.") })()
	unlock, err := lock(ctx, filepath.Join(folder, ".lock"))
	if err != nil {
		return failed
	}
	defer unlock()
	if k.program(a) != "" {
		return nil
	}
	place, err := os.MkdirTemp(folder, staging)
	if err != nil {
		return failed
	}
	defer os.RemoveAll(place)
	if a.Own == "" {
		err = antigravity.Install(ctx, http.Client{}, native(a, place))
	} else {
		err = k.vendor(ctx, a, place)
	}
	if err != nil || ctx.Err() != nil {
		return failed
	}
	if _, err = exec.LookPath(native(a, place)); err != nil {
		return failed
	}
	home := k.home(a, "program")
	if os.RemoveAll(home) != nil || os.Rename(place, home) != nil {
		return failed
	}
	return nil
}

func (k *Keeper) vendor(ctx context.Context, a Adapter, place string) error {
	bin := k.lookPath("npm")
	if bin == "" {
		return errors.New("Marshal needs npm to install " + a.Title + ".")
	}
	if _, err := k.findNode(ctx, a); err != nil {
		return err
	}
	return npm.Install(ctx, k.Run, npm.Order{Program: true, NPM: bin, Package: a.Own, Version: a.Release, Folder: place, Env: k.environment()})
}
