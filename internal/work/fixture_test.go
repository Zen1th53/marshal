package work

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func memory() Store {
	var mu sync.Mutex
	records := map[string]Record{}
	return Store{
		Save: func(r Record) error { mu.Lock(); defer mu.Unlock(); records[r.Kind+"/"+r.Key] = r; return nil },
		Load: func(kind, key string) (Record, bool, error) {
			mu.Lock()
			defer mu.Unlock()
			r, ok := records[kind+"/"+key]
			return r, ok, nil
		},
		List: func(kind string) (list []Record, _ error) {
			mu.Lock()
			defer mu.Unlock()
			for _, r := range records {
				if r.Kind == kind {
					list = append(list, r)
				}
			}
			return list, nil
		},
	}
}

func put(t *testing.T, folder, name, text string) {
	if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
		t.Error(err)
	}
}

// The tests make their temporary folders in one of their own. Its path is short, because
// that of a socket has to be.
func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("/tmp", "mw-")
	if err != nil {
		panic(err)
	}
	os.Setenv("TMPDIR", folder)
	code := m.Run()
	os.RemoveAll(folder)
	os.Exit(code)
}
