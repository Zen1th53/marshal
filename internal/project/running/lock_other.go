//go:build !unix

package running

import (
	"errors"
	"os"
)

func hold(*os.File) error { return errors.New("file locks are not written for this system yet") }

func held(*os.File) bool { return true }
