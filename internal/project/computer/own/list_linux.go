package own

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const startsOne = false

func list(context.Context) string {
	var out strings.Builder
	files, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue // it has just ended
		}
		// The name is in brackets and can hold anything.
		stat := string(data)
		f := strings.Fields(stat[strings.LastIndex(stat, ")")+1:])
		if len(f) < 22 {
			continue
		}
		pages, err := strconv.ParseUint(f[21], 10, 64)
		if err == nil {
			fmt.Fprintln(&out, filepath.Base(filepath.Dir(file)), f[1], pages*uint64(os.Getpagesize())>>10)
		}
	}
	return out.String()
}
