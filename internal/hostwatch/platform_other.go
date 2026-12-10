//go:build !darwin

package hostwatch

import "context"

type platformSampler struct{}

func (*platformSampler) read(context.Context, *Sample) bool { return false }

func defaultDiskMount() string { return "/" }
