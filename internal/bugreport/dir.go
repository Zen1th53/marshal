package bugreport

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// Dir is the machine-level folder for failure records, the crash file and
// saved reports. It is a state/log folder, never ~/.config, which many
// people sync as dotfiles:
//
//	macOS    ~/Library/Logs/Marshal
//	Windows  %LOCALAPPDATA%\Marshal\Logs
//	others   $XDG_STATE_HOME/marshal or ~/.local/state/marshal
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("no home folder for Marshal problem reports")
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Logs", "Marshal"), nil
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
			return filepath.Join(local, "Marshal", "Logs"), nil
		}
		return filepath.Join(home, "AppData", "Local", "Marshal", "Logs"), nil
	}
	if state := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(state) {
		return filepath.Join(state, "marshal"), nil
	}
	return filepath.Join(home, ".local", "state", "marshal"), nil
}

// ensureDir creates dir with owner-only permissions.
func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// writeFileAtomic replaces path with data (mode 0600) through a temporary
// file in the same folder, so a reader never sees a partial file.
func writeFileAtomic(path string, data []byte) error {
	if err := ensureDir(filepath.Dir(path)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// WriteReportFile saves a rendered report at path (mode 0600; a new parent
// folder gets 0700).
func WriteReportFile(path string, data []byte) error {
	return writeFileAtomic(path, data)
}

// DefaultReportPath is where `marshal report` saves report id when no
// --output is given.
func DefaultReportPath(id string) (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "reports", "marshal-report-"+id+".md"), nil
}
