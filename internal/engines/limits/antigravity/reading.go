package antigravity

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FreshFor is the lifetime used by the Marshal that saves the reading.
const FreshFor = 30 * time.Minute

type Window struct {
	Group, Name string
	Used        float64
	Span        time.Duration
	Reset       time.Time
}

// Saved reads only the earlier Marshal's quota report. Its timestamp belongs
// to the reading. The last result distinguishes unreadable data from no report.
func Saved(now time.Time) ([]Window, time.Time, bool) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, time.Time{}, true
	}
	path := filepath.Join(dir, "marshal", "agy-usage.json")
	const size = 64 << 10
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, time.Time{}, false
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > size {
		return nil, time.Time{}, true
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, true
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, size+1))
	var report struct {
		At      time.Time
		Windows []struct {
			Label       string
			LeftPercent *float64
			ResetsAt    time.Time
			Disabled    bool
		}
	}
	if err != nil || len(data) > size || json.Unmarshal(data, &report) != nil || report.At.IsZero() || report.Windows == nil {
		return nil, time.Time{}, true
	}
	if report.At.After(now) || now.Sub(report.At) >= FreshFor {
		return nil, time.Time{}, false
	}
	var windows []Window
	seen := map[string]bool{}
	for _, w := range report.Windows {
		if seen[w.Label] {
			return nil, time.Time{}, true
		}
		seen[w.Label] = true
		if w.Disabled || w.LeftPercent == nil || *w.LeftPercent < 0 || *w.LeftPercent > 100 || !w.ResetsAt.After(now) {
			continue
		}
		group, ok := strings.CutSuffix(w.Label, " 5h")
		span := 5 * time.Hour
		if !ok {
			group, ok = strings.CutSuffix(w.Label, " wk")
			if !ok {
				continue
			}
			span = 7 * 24 * time.Hour
		}
		switch group {
		case "Gemini", "Claude and GPT", "Gemini 4 Argon":
			windows = append(windows, Window{group, w.Label, 100 - *w.LeftPercent, span, w.ResetsAt})
		}
	}
	return windows, report.At, false
}
