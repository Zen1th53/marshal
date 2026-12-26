//go:build !darwin && !linux

package own

import "context"

func list(context.Context) string { return "" }
