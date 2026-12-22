//go:build !unix

package isolatedhome

import "os"

func ownedByUser(os.FileInfo) bool { return true }
