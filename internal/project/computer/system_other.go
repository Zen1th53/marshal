//go:build !darwin && !linux

package computer

import "context"

var askHeat func(context.Context) string

func readSystem(*Sample) {}
