//go:build !unix

package background

import (
	"errors"
	"os"
)

func hold(*os.File) (bool, error) {
	return false, errors.New("file locks are not written for this system yet")
}
