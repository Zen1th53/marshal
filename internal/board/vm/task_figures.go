package vm

import (
	"fmt"
	"strings"
	"time"
)

// TaskFigures is what a finished task took and changed. Nil is unknown.
type TaskFigures struct {
	DurationMs, OutputTokens, ModelMs *int64
	Files, Added, Removed             *int
}

// Line is "3m 10s · 4 files +80 −12 · 6.2k tokens · 33 tok/s" without the parts
// that are not known. The tokens are those the model wrote, and the speed is
// over the model's own time, which the time of the process never stands in for.
func (f TaskFigures) Line() string {
	var out []string
	if f.DurationMs != nil && *f.DurationMs > 0 {
		out = append(out, figureTime(time.Duration(*f.DurationMs)*time.Millisecond))
	}
	if f.Files != nil {
		files := fmt.Sprintf("%d files", *f.Files)
		if *f.Files == 1 {
			files = "1 file"
		}
		if f.Added != nil && f.Removed != nil {
			files += fmt.Sprintf(" +%d −%d", *f.Added, *f.Removed)
		}
		out = append(out, files)
	}
	if f.OutputTokens != nil && *f.OutputTokens > 0 {
		out = append(out, figureCount(*f.OutputTokens)+" tokens")
		if f.ModelMs != nil && *f.ModelMs > 0 {
			rate := float64(*f.OutputTokens) * 1000 / float64(*f.ModelMs)
			if n := RateFigure(&rate); n != nil {
				speed := fmt.Sprint(*n)
				if *n == 0 {
					speed = "<1"
				}
				out = append(out, speed+" tok/s")
			}
		}
	}
	return strings.Join(out, " · ")
}

func figureTime(d time.Duration) string {
	s := int64(d / time.Second)
	switch {
	case s < 1:
		return "<1s"
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %dm", s/3600, s%3600/60)
}

func figureCount(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 999_950:
		return strings.Replace(fmt.Sprintf("%.1fk", float64(n)/1000), ".0k", "k", 1)
	}
	return strings.Replace(fmt.Sprintf("%.1fM", float64(n)/1e6), ".0M", "M", 1)
}
