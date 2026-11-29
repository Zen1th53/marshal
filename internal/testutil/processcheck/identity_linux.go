//go:build linux

package processcheck

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

// Workers may report a PID in their private namespace. Resolve the fixture's
// unique environment marker in the host namespace before asserting or killing.
func descendantPIDs(_ int, token string) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		panic(err)
	}
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 {
			continue
		}
		env, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "environ"))
		if err != nil {
			continue
		}
		for _, value := range bytes.Split(env, []byte{0}) {
			if string(value) == token {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}
