package opennode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// marker is what an earlier Marshal wrote into a project's folder to say which
// project it is. It travels with the folder, so a moved project is known again.
// It is only read, never written, and only compared: it names no file of ours.
type marker struct {
	Project string `json:"project_id,omitempty"`
	Copy    string `json:"copy_id,omitempty"` // set when a copy became a project of its own
}

// readMarker returns the marker in a folder, or none when it is missing or
// cannot be understood.
func readMarker(folder string) marker {
	data, err := os.ReadFile(filepath.Join(folder, ".marshal", "project.json"))
	if err != nil {
		return marker{}
	}
	var m marker
	if json.Unmarshal(data, &m) != nil || m.Project == "" {
		return marker{}
	}
	return m
}

// sameFolder also knows one folder written in two ways on a disk that does not
// tell capital letters from small ones.
func sameFolder(a, b string) bool {
	if a == b {
		return true
	}
	if !strings.EqualFold(a, b) {
		return false
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}
