//go:build !linux && !darwin

package cli

func centreInstanceMember(int, string) (bool, bool) { return false, false }
