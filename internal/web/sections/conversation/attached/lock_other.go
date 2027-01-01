//go:build !unix && !windows

package attached

import (
	"errors"
	"os"
)

func lock(*os.File) error { return errors.New("no file locks on this system") }

func free(string) bool { return false }
