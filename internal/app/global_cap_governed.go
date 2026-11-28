//go:build !governed

package app

import "github.com/Zen1th53/marshal/internal/marshal"

func projectGlobalCap(settings marshal.Settings) int { return settings.GlobalCap }
