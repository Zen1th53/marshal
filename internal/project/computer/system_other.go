//go:build !darwin && !linux && !windows

package computer

import "context"

var askHeat func(context.Context) string

func readSystem(*Sample) {}
