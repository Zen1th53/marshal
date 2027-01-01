package opennode

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// A mapped drive can allow opening a folder but refuse enumeration of
// an ancestor. Ask the open handle for its final path in that case.
func resolveLinks(asked string) (string, error) {
	path, err := filepath.EvalSymlinks(asked)
	if err == nil {
		return path, nil
	}
	dir, bad := os.Open(asked)
	if bad != nil {
		return "", err
	}
	defer dir.Close()
	buf := make([]uint16, 32768)
	n, bad := windows.GetFinalPathNameByHandle(windows.Handle(dir.Fd()), &buf[0], uint32(len(buf)), 0)
	if bad != nil || n == 0 || int(n) >= len(buf) {
		return "", err
	}
	path = windows.UTF16ToString(buf[:n])
	if unc, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		path = `\\` + unc
	} else {
		path = strings.TrimPrefix(path, `\\?\`)
	}
	info, bad := dir.Stat()
	if bad != nil || !info.IsDir() || !filepath.IsAbs(path) {
		return "", err
	}
	again, bad := os.Stat(path)
	if bad != nil || !os.SameFile(info, again) {
		return "", err
	}
	return path, nil
}
