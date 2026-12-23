//go:build race

package tui

import "time"

// The race detector makes the reads several times slower.
func init() { webSettingsWait = 10 * time.Second }
