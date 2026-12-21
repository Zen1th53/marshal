package projectid

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
)

// PathHash returns a stable 8-character hexadecimal hash of where a project
// is: the project root with symlinks resolved. It names things that belong to
// one directory on one machine, such as terminal sessions. It is not a
// project identity: a moved project gets a different hash and keeps its ID.
//
// Names of running sessions carry this value, so it must not change.
func PathHash(projectRoot string) string {
	resolved := projectRoot
	if r, err := filepath.EvalSymlinks(projectRoot); err == nil {
		resolved = r
	}
	sum := sha256.Sum256([]byte(filepath.Clean(resolved)))
	return hex.EncodeToString(sum[:4])
}
