package disks

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Disk is one place where files go. Volumes that share their free space, as on a
// Mac, are one disk.
type Disk struct {
	Place       string // where it is in the system, such as "/"
	Total, Free uint64 // bytes; free is what the user can still write

	// What is on it.
	Project bool // the project's folder
	System  bool // the system
	GoCache bool // what Go keeps of its builds, which grows with every check
}

// volume is one line of the system's list.
type volume struct {
	place string
	disk  string // the same for volumes that share their space; "" for one that is not to be looked at
}

// List returns the disks of this computer. Disks on other computers are not
// asked, because one that does not answer would hold everything up.
func List(project string) []Disk { return list(volumes(), project, goCache(), Size) }

func list(all []volume, project, cache string, size func(string) (total, free uint64, known bool)) []Disk {
	holds := func(path string) string {
		if path == "" {
			return ""
		}
		return holding(all, path).disk
	}
	its, system, caches := holds(real(project)), holds("/"), holds(real(cache))
	var found []Disk
	var seen []string
	for _, v := range all {
		if v.disk == "" || slices.Contains(seen, v.disk) {
			continue
		}
		seen = append(seen, v.disk)
		if total, free, known := size(v.place); known {
			found = append(found, Disk{Place: v.place, Total: total, Free: free,
				Project: v.disk == its, System: v.disk == system, GoCache: v.disk == caches})
		}
	}
	return found
}

// holding is the volume with this path: the one with the longest place around it,
// and of two at one place the later one, which lies over the other.
func holding(all []volume, path string) (at volume) {
	for _, v := range all {
		inside := v.place == "/" || path == v.place || strings.HasPrefix(path, v.place+"/")
		if inside && len(v.place) >= len(at.place) {
			at = v
		}
	}
	return at
}

// real is where a path really is; "" when it is not there.
func real(path string) string {
	if path == "" {
		return ""
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	return path
}

// goCache is where Go keeps its builds unless its own settings file says
// otherwise. Go is not asked, because that would start a program.
func goCache() string {
	if dir := os.Getenv("GOCACHE"); dir != "" {
		return dir // "off" is no folder
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "go-build")
}
