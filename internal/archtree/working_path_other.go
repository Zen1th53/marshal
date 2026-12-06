//go:build !darwin && !linux

package archtree

import (
	"os"
	"path/filepath"
)

func openWorkingPath(root *os.Root, rel string) (*os.File, error) {
	if _, err := LstatWorkingPath(root, rel); err != nil {
		return nil, err
	}
	file, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, err
	}
	if _, err := LstatWorkingPath(root, rel); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func readWorkingLink(root *os.Root, rel string) (string, error) {
	if _, err := LstatWorkingPath(root, rel); err != nil {
		return "", err
	}
	target, err := root.Readlink(filepath.FromSlash(rel))
	if err != nil {
		return "", err
	}
	if _, err := LstatWorkingPath(root, rel); err != nil {
		return "", err
	}
	return target, nil
}
