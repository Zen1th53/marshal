package earlier

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

var (
	copyFolder = regexp.MustCompile(`^marshal-earlier-[0-9]+$`)
	copyFiles  = []string{"copy.db", "copy.db-wal", "copy.db-journal", "copy.db-shm"}
)

// longestRead is far more than reading a copy takes.
const longestRead = time.Hour

// Clear removes from the folder in the copies of old files that readBase made and could
// not remove, because its program was killed. What holds anything else stays.
func Clear(in string) {
	all, _ := os.ReadDir(in)
	for _, e := range all {
		if !e.IsDir() || !copyFolder.MatchString(e.Name()) {
			continue
		}
		folder := filepath.Join(in, e.Name())
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < longestRead {
			continue
		}
		inside, err := os.ReadDir(folder) // that of another user cannot be read
		if err != nil || slices.ContainsFunc(inside, func(f os.DirEntry) bool {
			return !f.Type().IsRegular() || !slices.Contains(copyFiles, f.Name())
		}) {
			continue
		}
		for _, f := range inside {
			os.Remove(filepath.Join(folder, f.Name()))
		}
		os.Remove(folder)
	}
}
