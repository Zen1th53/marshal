//go:build darwin

package processgroup

import (
	"fmt"
	"time"
)

func startTime(ref Reference) (time.Time, error) {
	var sec, usec int64
	if _, err := fmt.Sscanf(ref.Start, "%d:%d", &sec, &usec); err != nil {
		return time.Time{}, err
	}
	return time.Unix(sec, usec*1000), nil
}
