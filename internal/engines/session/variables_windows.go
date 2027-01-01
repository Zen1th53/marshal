package session

import "strings"

func variable(name string) string { return strings.ToUpper(name) }
func systemVariable(name string) bool {
	switch name {
	case "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "TEMP", "TMP", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA", "USERNAME", "HOMEDRIVE", "HOMEPATH":
		return true
	}
	return false
}
