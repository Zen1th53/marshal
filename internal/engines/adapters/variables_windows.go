package adapters

import "strings"

func variable(name string) string { return strings.ToUpper(name) }
func pathList(entry string) (string, bool) {
	key, value, ok := strings.Cut(entry, "=")
	return value, ok && strings.EqualFold(key, "PATH")
}

func systemVariable(name string) bool {
	switch variable(name) {
	case "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "TEMP", "TMP", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA", "USERNAME", "HOMEDRIVE", "HOMEPATH":
		return true
	}
	return false
}
