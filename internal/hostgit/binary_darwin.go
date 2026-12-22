package hostgit

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const appleGit = "/usr/bin/git"

// gitBinary is the system's Git, never one that PATH names. On a Mac
// /usr/bin/git only looks up the Git of the selected developer tools and
// starts that one, which doubles the time of every call. The same Git is
// started directly when it is known, and /usr/bin/git otherwise.
func gitBinary() string {
	path := developerGit()
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
		return path
	}
	return appleGit
}

// developerGit asks once which developer tools are selected. xcode-select
// only prints the folder: without the tools it fails and opens no window.
var developerGit = sync.OnceValue(func() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/xcode-select", "-p").Output()
	if dir := strings.TrimSpace(string(out)); err == nil && filepath.IsAbs(dir) {
		return filepath.Join(dir, "usr", "bin", "git")
	}
	return appleGit
})
