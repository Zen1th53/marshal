package computer

import "context"

var askHeat func(context.Context) string // Linux gives degrees instead

func readSystem(s *Sample) { readFrom("/proc", "/sys", s) }
