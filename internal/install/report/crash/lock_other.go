//go:build !unix

package crash

import (
	"errors"
	"os"
)

func lock(*os.File) error { return errors.New("not supported on this system") }
