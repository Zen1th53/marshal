package execution

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// ParseRetryAfter parses standard HTTP Retry-After headers (seconds or HTTP date).
func ParseRetryAfter(headerVal string, now time.Time) (time.Duration, error) {
	if headerVal == "" {
		return 0, fmt.Errorf("empty retry-after header")
	}

	// First try integer seconds
	if secs, err := strconv.ParseFloat(headerVal, 64); err == nil {
		if secs < 0 {
			return 0, fmt.Errorf("negative retry-after value: %f", secs)
		}
		return time.Duration(secs * float64(time.Second)), nil
	}

	// Next try HTTP dates (RFC1123, RFC850, ANSIC)
	formats := []string{
		http.TimeFormat,
		time.RFC850,
		time.ANSIC,
	}

	for _, format := range formats {
		if t, err := time.Parse(format, headerVal); err == nil {
			if t.Before(now) {
				return 0, nil
			}
			return t.Sub(now), nil
		}
	}

	return 0, fmt.Errorf("unrecognized retry-after format: %q", headerVal)
}
