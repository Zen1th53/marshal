package ownership

import (
	"io/fs"
	"strings"
)

// Valid accepts canonical slash paths. A dot names the root.
func Valid(name string) bool {
	return fs.ValidPath(name) && !strings.ContainsAny(name, "\\:\r\n\x00") && strings.TrimSpace(name) == name
}

// Overlap compares whole path components, so orders and orders-old
// can run together, while orders and orders/otp cannot.
func Overlap(a, b string) bool {
	return a == "." || b == "." || a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
