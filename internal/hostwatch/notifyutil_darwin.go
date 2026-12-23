package hostwatch

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

const (
	darwinNotifyutil         = "/usr/bin/notifyutil"
	darwinThermalPressureKey = "com.apple.system.thermalpressurelevel"
)

// darwinThermalPressure reads how hard macOS is working against heat, as a
// word: the system gives a level, not degrees. No administrator rights are
// needed. Any failure gives "", which means unknown.
//
// The tool also prints 0 for a key that nobody has set, so "nominal" means
// that macOS reports no heat problem. It does not prove that the Mac is cool.
func darwinThermalPressure(ctx context.Context, binary string) string {
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	output, err := exec.CommandContext(ctx, binary, "-g", darwinThermalPressureKey).Output()
	if err != nil {
		return ""
	}
	return parseDarwinThermalPressure(string(output))
}

// parseDarwinThermalPressure accepts exactly one "key level" line. The levels
// are those of OSThermalPressureLevel in libkern/OSThermalNotification.h.
func parseDarwinThermalPressure(output string) string {
	fields := strings.Fields(output)
	if len(fields) != 2 || fields[0] != darwinThermalPressureKey {
		return ""
	}
	switch fields[1] {
	case "0":
		return "nominal"
	case "1":
		return "moderate"
	case "2":
		return "heavy"
	case "3":
		return "trapping"
	case "4":
		return "sleeping"
	}
	return ""
}
