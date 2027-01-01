//go:build !unix && !windows

package running

import (
	"errors"
	"os"
)

func hold(*os.File) error { return errors.New("file locks are not written for this system yet") }

func held(*os.File) bool { return true }

func Lock(string, bool) (func(), error) {
	return nil, errors.New("File locks are unavailable on this system.")
}
