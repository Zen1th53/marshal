package project

import (
	"errors"
	"os"
	"path/filepath"
)

func stateDir() (string, error) {
	dir := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(dir) {
		return "", errors.New("Marshal needs a local folder for this user to save its data.")
	}
	return filepath.Join(dir, "Marshal", "tree"), nil
}
