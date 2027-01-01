//go:build !windows

package opennode

import "path/filepath"

func resolveLinks(asked string) (string, error) { return filepath.EvalSymlinks(asked) }
