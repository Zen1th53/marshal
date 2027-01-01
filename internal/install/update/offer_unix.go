//go:build !windows

package update

import "fmt"

const manual = ""

func offer(version, have string) string {
	return fmt.Sprintf("Marshal %s is there; you have %s.", version, have)
}
