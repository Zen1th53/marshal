// Package isolatedhome lets a test run a second Marshal next to the one in use.
//
// Most of what Marshal keeps follows HOME or TMPDIR. A few short paths do not:
// they are the same for every Marshal of a user, whatever its HOME, so that a
// launch with another HOME still finds the Marshal that runs in a project and
// so that Unix sockets stay under their length limit. With Variable set, all
// of them move into one folder that belongs to this HOME alone.
package isolatedhome

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

// Variable is for tests. "1" gives every HOME, except the account's own, a
// folder of its own for the paths that otherwise do not follow HOME.
const Variable = "MARSHAL_ISOLATE_BY_HOME"

// Path returns usual, or this HOME's own folder in an isolated run.
func Path(usual string) string {
	if folder, on := folder(); on {
		return folder
	}
	return usual
}

// On reports whether this process is an isolated run.
func On() bool {
	_, on := folder()
	return on
}

// Prepare is Path for a caller about to create something there: it also makes
// this HOME's own folder. It never falls back to usual in an isolated run.
func Prepare(usual string) (string, error) {
	folder, on := folder()
	if !on {
		return usual, nil
	}
	if err := os.Mkdir(folder, 0o700); err != nil && !os.IsExist(err) {
		return "", fmt.Errorf("folder of the isolated run: %w", err)
	}
	info, err := os.Lstat(folder)
	if err != nil {
		return "", fmt.Errorf("folder of the isolated run: %w", err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 || !ownedByUser(info) {
		return "", fmt.Errorf("folder of the isolated run: %s is not a private folder of this user", folder)
	}
	return folder, nil
}

// folder is short however long HOME is, because sockets are created below it.
// It does not follow TMPDIR, which may differ between processes of one run.
func folder() (string, bool) {
	if os.Getenv(Variable) != "1" {
		return "", false
	}
	home := canonical(os.Getenv("HOME"))
	if account, err := user.LookupId(strconv.Itoa(os.Getuid())); err == nil && account.HomeDir != "" && canonical(account.HomeDir) == home {
		return "", false
	}
	sum := sha256.Sum256([]byte(strconv.Itoa(os.Geteuid()) + "\x00" + home))
	return filepath.Join(canonical("/tmp"), fmt.Sprintf("marshal-h%x", sum[:6])), true
}

func canonical(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
