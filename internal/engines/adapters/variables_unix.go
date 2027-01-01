//go:build !windows

package adapters

import "strings"

func variable(name string) string          { return name }
func pathList(entry string) (string, bool) { return strings.CutPrefix(entry, "PATH=") }
func systemVariable(string) bool           { return false }
