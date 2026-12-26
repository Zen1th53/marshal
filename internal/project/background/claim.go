package background

import (
	"os"
	"path/filepath"
)

// Claim makes this program the only one in the background for a project, until
// release or its end. free is false when another one is that already.
func Claim(dir, project string) (release func(), free bool, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(filepath.Join(dir, project+".background"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if free, err = hold(f); err != nil || !free {
		f.Close()
		return nil, false, err
	}
	return func() { f.Close() }, true, nil // the file stays: taking it away could let two in
}
