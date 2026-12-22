//go:build !linux && !darwin

package measure

import "github.com/Zen1th53/marshal/internal/processgroup"

func residentMemory([]processgroup.Reference) (uint64, bool) { return 0, false }
