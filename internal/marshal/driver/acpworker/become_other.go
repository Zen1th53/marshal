//go:build !unix

package acpworker

import "errors"

func become([]string, []string) error { return errors.New("workers need Linux or macOS") }
