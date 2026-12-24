package computer

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// readFrom reads what Linux tells in files. It is built everywhere, so that it
// can be tried everywhere.
func readFrom(proc, sys string, s *Sample) {
	for line := range lines(proc, "cpuinfo") {
		key, value, _ := strings.Cut(line, ":")
		switch strings.TrimSpace(key) {
		case "processor":
			s.Threads++
		case "model name":
			s.CPU = strings.TrimSpace(value)
		}
	}
	for line := range lines(proc, "loadavg") {
		if f := numbers(strings.Fields(line), 3); f != nil {
			s.Load, s.LoadKnown = [3]float64(f), true
		}
		break
	}
	for line := range lines(proc, "stat") {
		rest, first := strings.CutPrefix(line, "cpu ")
		// user, nice, system, idle, iowait, irq, softirq, steal; what follows is
		// counted in them already.
		if f := numbers(strings.Fields(rest), 8); first && f != nil {
			for i, n := range f {
				s.Ticks += uint64(n)
				if i == 3 || i == 4 {
					s.Idle += uint64(n)
				}
			}
			s.TicksKnown = true
		}
		break
	}
	var total, free bool
	for line := range lines(proc, "meminfo") {
		key, value, _ := strings.Cut(line, ":")
		f := numbers(strings.Fields(value), 1)
		if f == nil {
			continue
		}
		switch key {
		case "MemTotal":
			s.MemoryTotal, total = uint64(f[0])<<10, true
		case "MemAvailable":
			s.MemoryFree, free = uint64(f[0])<<10, true
		}
	}
	s.MemoryKnown = total && free
	s.Celsius, s.CelsiusKnown = degrees(sys)
	s.Slowed, s.SlowedKnown = timesSlowed(sys)
}

// timesSlowed adds up how often the processors slowed themselves down. Every thread
// tells the number of its whole processor.
func timesSlowed(sys string) (times uint64, known bool) {
	of := map[string]uint64{}
	files, _ := filepath.Glob(filepath.Join(sys, "devices/system/cpu/cpu[0-9]*/thermal_throttle/package_throttle_count"))
	for _, file := range files {
		if n, err := strconv.ParseUint(text(file), 10, 64); err == nil {
			processor := text(filepath.Join(filepath.Dir(file), "../topology/physical_package_id"))
			of[processor], known = max(of[processor], n), true
		}
	}
	for _, n := range of {
		times += n
	}
	return times, known
}

// degrees is the temperature of the processor as its own sensor tells it, the
// hottest one when there are several processors.
func degrees(sys string) (hottest float64, known bool) {
	chips, _ := filepath.Glob(filepath.Join(sys, "class/hwmon/*"))
	for _, chip := range chips {
		driver := text(filepath.Join(chip, "name"))
		inputs, _ := filepath.Glob(filepath.Join(chip, "temp*_input"))
		for _, input := range inputs {
			label := text(strings.TrimSuffix(input, "_input") + "_label")
			switch driver {
			case "coretemp":
				if !strings.HasPrefix(label, "Package id") {
					continue
				}
			case "k10temp", "zenpower":
				if label != "Tctl" && label != "Tdie" {
					continue
				}
			case "cpu_thermal":
			default:
				continue
			}
			milli, err := strconv.ParseFloat(text(input), 64)
			// A sensor that is not connected gives numbers far outside.
			if c := milli / 1000; err == nil && c > 0 && c < 150 {
				hottest, known = max(hottest, c), true
			}
		}
	}
	return hottest, known
}

func lines(dir, name string) func(func(string) bool) {
	data, _ := os.ReadFile(filepath.Join(dir, name))
	return strings.Lines(string(data))
}

func text(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimSpace(string(data))
}

// numbers are the first n fields, or nil when they are not all numbers.
func numbers(fields []string, n int) []float64 {
	if len(fields) < n {
		return nil
	}
	list := make([]float64, n)
	for i := range list {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil || v < 0 {
			return nil
		}
		list[i] = v
	}
	return list
}
