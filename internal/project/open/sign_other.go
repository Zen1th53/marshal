//go:build !darwin && !linux

package opennode

func numbers(string) (number uint64, made int64) { return 0, 0 }
