//go:build !darwin && !linux

package own

import "context"

const startsOne = false

func list(context.Context) string { return "" }
