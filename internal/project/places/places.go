package places

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Make returns the folder of that name below the project's state place, and
// makes it when it is not there. Capital and small letters name the same
// folder, on every disk. What is in the folder is never looked at or removed.
func Make(home, name string) (string, error) {
	if !plain(name) {
		return "", errors.New("Folder names can contain only letters, digits and dashes.")
	}
	dir := filepath.Join(home, "places", strings.ToLower(name))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", errors.New("Marshal could not create the project data folder.")
	}
	return dir, nil
}

func plain(name string) bool {
	for _, c := range []byte(name) {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-':
		default:
			return false
		}
	}
	return name != ""
}
