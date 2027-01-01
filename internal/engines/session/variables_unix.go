//go:build !windows

package session

func variable(name string) string { return name }
func systemVariable(string) bool  { return false }
