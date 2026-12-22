package hostwatch

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The readings in this file are kept for the record. No rule, warning or worker
// start uses them, so they are not part of Sample.

// SensorsEvery is the shortest time between two sensor readings.
const SensorsEvery = time.Minute

// SensorValue is one number a sensor gave. Without Known the number means
// nothing, and Why says what was missing.
type SensorValue struct {
	Value float64
	Known bool
	Why   string
}

// TemperatureSensor is one temperature input of a hardware monitoring chip.
// Two chips may share a name, and the kernel may order chips differently after
// a restart, so chip and label do not identify a device.
type TemperatureSensor struct {
	Chip  string // the driver's name, such as "coretemp"
	Label string // the chip's own label, or the input's name such as "temp1"
	C     SensorValue
	// HighC and CriticalC are the limits the chip itself names, in degrees C.
	HighC     SensorValue
	CriticalC SensorValue
}

// SensorReadings is one look at the sensors. The zero value means that nothing
// has been read yet.
type SensorReadings struct {
	At time.Time

	// Temperatures is meaningful only with TemperaturesKnown: known and empty
	// means that this machine has no such sensor. Otherwise TemperaturesWhy
	// says why the list could not be read.
	Temperatures      []TemperatureSensor
	TemperaturesKnown bool
	TemperaturesWhy   string

	// Load is the load average over 1, 5 and 15 minutes.
	Load [3]SensorValue
}

type sensorState struct {
	mu     sync.Mutex
	last   SensorReadings
	sysctl string // optional override for the sysctl path
}

// Sensors returns the latest readings, which Read refreshes at most once every
// SensorsEvery. A value that could not be read the last time is unknown; it
// never keeps an older number.
func (s *Sampler) Sensors() SensorReadings {
	s.sensors.mu.Lock()
	defer s.sensors.mu.Unlock()
	out := s.sensors.last
	out.Temperatures = slices.Clone(out.Temperatures)
	return out
}

// readSensors only reads sample, which already holds the load on Linux.
func (s *Sampler) readSensors(ctx context.Context, procRoot, sysRoot string, sample *Sample) {
	s.sensors.mu.Lock()
	defer s.sensors.mu.Unlock()
	if age := sample.At.Sub(s.sensors.last.At); !s.sensors.last.At.IsZero() && age >= 0 && age < SensorsEvery {
		return
	}
	next := SensorReadings{At: sample.At}
	next.Temperatures, next.TemperaturesWhy = readTemperatures(sysRoot)
	next.TemperaturesKnown = next.TemperaturesWhy == ""
	switch {
	case sample.CPULoadAvgKnown:
		for i, load := range []float64{sample.CPULoadAvg1, sample.CPULoadAvg5, sample.CPULoadAvg15} {
			next.Load[i] = plausible(load, 0, math.MaxFloat64)
		}
	case runtime.GOOS == "darwin" && procRoot == "/proc":
		sysctl := s.sensors.sysctl
		if sysctl == "" {
			sysctl = "/usr/sbin/sysctl"
		}
		next.Load = readSysctlLoad(ctx, sysctl)
	default:
		next.Load = unknownLoad("the load could not be read")
	}
	if ctx.Err() != nil {
		return
	}
	s.sensors.last = next
}

func unknownSensor(why string) SensorValue { return SensorValue{Why: why} }

func plausible(value, low, high float64) SensorValue {
	if !(value >= low && value <= high) { // also refuses NaN
		return unknownSensor("the value is not plausible")
	}
	return SensorValue{Value: value, Known: true}
}

const (
	// Chips give numbers far outside these for an input that is not connected
	// or a limit that is not set.
	lowestSensorC  = -60
	highestSensorC = 150
)

var temperatureInput = regexp.MustCompile(`^temp([0-9]+)_input$`)

// readTemperatures lists the temperature inputs of all chips. A reason means
// that the list itself could not be read.
func readTemperatures(sysRoot string) ([]TemperatureSensor, string) {
	dir := filepath.Join(sysRoot, "class/hwmon")
	chips, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "this system does not list its sensors in files"
	}
	if err != nil {
		return nil, "the list of sensors could not be read"
	}
	var found []TemperatureSensor
	for _, entry := range chips {
		chipDir := filepath.Join(dir, entry.Name())
		files, err := os.ReadDir(chipDir)
		if err != nil {
			continue
		}
		var inputs []int
		for _, file := range files {
			if match := temperatureInput.FindStringSubmatch(file.Name()); match != nil {
				if n, err := strconv.Atoi(match[1]); err == nil {
					inputs = append(inputs, n)
				}
			}
		}
		slices.Sort(inputs)
		chip := sensorText(filepath.Join(chipDir, "name"))
		if chip == "" {
			chip = "unknown"
		}
		for _, n := range inputs {
			input := fmt.Sprintf("temp%d", n)
			prefix := filepath.Join(chipDir, input)
			sensor := TemperatureSensor{
				Chip: chip, Label: sensorText(prefix + "_label"),
				C:         readMillidegrees(prefix+"_input", lowestSensorC),
				HighC:     readMillidegrees(prefix+"_max", 1),
				CriticalC: readMillidegrees(prefix+"_crit", 1),
			}
			if sensor.Label == "" {
				sensor.Label = input
			}
			if sensorText(prefix+"_fault") == "1" {
				sensor.C = unknownSensor("the chip reports a faulty sensor")
			}
			found = append(found, sensor)
		}
	}
	return found, ""
}

// sensorText is the text of a small file, or "" when it cannot be read.
func sensorText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func readMillidegrees(path string, lowest float64) SensorValue {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return unknownSensor("the chip does not give it")
	}
	if err != nil {
		return unknownSensor("the value could not be read")
	}
	milli, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return unknownSensor("the value is not a number")
	}
	return plausible(float64(milli)/1000, lowest, highestSensorC)
}

func unknownLoad(why string) [3]SensorValue {
	return [3]SensorValue{unknownSensor(why), unknownSensor(why), unknownSensor(why)}
}

func readSysctlLoad(ctx context.Context, binary string) [3]SensorValue {
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	output, err := exec.CommandContext(ctx, binary, "-n", "vm.loadavg").Output()
	if err != nil {
		return unknownLoad("the load could not be read")
	}
	return parseSysctlLoad(string(output))
}

// parseSysctlLoad accepts exactly "{ 1.23 4.56 7.89 }". Some languages write
// the numbers with a decimal comma.
func parseSysctlLoad(output string) [3]SensorValue {
	fields := strings.Fields(output)
	if len(fields) != 5 || fields[0] != "{" || fields[4] != "}" {
		return unknownLoad("the answer was not understood")
	}
	var load [3]SensorValue
	for i, field := range fields[1:4] {
		value, err := strconv.ParseFloat(strings.Replace(field, ",", ".", 1), 64)
		if err != nil {
			return unknownLoad("the answer was not understood")
		}
		if load[i] = plausible(value, 0, math.MaxFloat64); !load[i].Known {
			return unknownLoad(load[i].Why)
		}
	}
	return load
}
