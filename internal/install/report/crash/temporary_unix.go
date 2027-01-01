//go:build !windows

package crash

import "os"

func temporaryFile(folder string) (*os.File, error) { return os.CreateTemp(folder, "crash-*.new") }
func openClaim(name string) (*os.File, error)       { return os.Open(name) }
