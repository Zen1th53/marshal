package update

import "fmt"

const manual = "Close Marshal and install the new version manually."

func offer(version, have string) string {
	return fmt.Sprintf("Marshal %s is available. You have %s. %s", version, have, manual)
}
