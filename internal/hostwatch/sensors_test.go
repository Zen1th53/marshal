package hostwatch

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// syntheticChips writes a hand-made sensor tree: "hwmon0/temp1_input" -> text.
func syntheticChips(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		path := filepath.Join(root, "class/hwmon", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(files[name]+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func celsius(c float64) SensorValue { return SensorValue{Value: c, Known: true} }

func TestSyntheticTemperatures(t *testing.T) {
	const missing, odd, text = "the chip does not give it", "the value is not plausible", "the value is not a number"
	root := syntheticChips(t, map[string]string{
		"hwmon0/name": "coretemp", "hwmon0/temp1_label": "Package id 0",
		"hwmon0/temp1_input": "97000", "hwmon0/temp1_max": "80000", "hwmon0/temp1_crit": "100000",
		"hwmon0/temp10_input": "41000", "hwmon0/temp2_input": "40500",
		// Two chips with one name stay two sensors.
		"hwmon1/name": "nvme", "hwmon1/temp1_input": "44850", "hwmon1/temp1_max": "65261850", "hwmon1/temp1_crit": "84850",
		"hwmon2/name": "nvme", "hwmon2/temp1_input": "", "hwmon2/temp1_crit": "0",
		"hwmon3/name": "board", "hwmon3/temp1_input": "-273150", "hwmon3/temp2_input": "n/a",
		"hwmon3/temp3_input": "30000", "hwmon3/temp3_fault": "1",
		"hwmon4/name": "fan-only", "hwmon4/fan1_input": "1200",
		"hwmon5/temp1_input": "-5000",
	})
	// An input that exists and cannot be read.
	if err := os.Mkdir(filepath.Join(root, "class/hwmon/hwmon3/temp4_input"), 0o755); err != nil {
		t.Fatal(err)
	}
	none := unknownSensor(missing)
	want := []TemperatureSensor{
		{"coretemp", "Package id 0", celsius(97), celsius(80), celsius(100)},
		{"coretemp", "temp2", celsius(40.5), none, none},
		{"coretemp", "temp10", celsius(41), none, none},
		{"nvme", "temp1", celsius(44.85), unknownSensor(odd), celsius(84.85)},
		{"nvme", "temp1", unknownSensor(text), none, unknownSensor(odd)},
		{"board", "temp1", unknownSensor(odd), none, none},
		{"board", "temp2", unknownSensor(text), none, none},
		{"board", "temp3", unknownSensor("the chip reports a faulty sensor"), none, none},
		{"board", "temp4", unknownSensor("the value could not be read"), none, none},
		{"unknown", "temp1", celsius(-5), none, none},
	}
	got, why := readTemperatures(root)
	if why != "" || !reflect.DeepEqual(got, want) {
		t.Errorf("why %q, sensors\n%+v\nwant\n%+v", why, got, want)
	}
}

// The file holds the readings of a real laptop, one "chip/file=text" per line.
func TestRecordedLaptopTemperatures(t *testing.T) {
	data, err := os.ReadFile("testdata/sensors/recorded_linux_laptop.txt")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for line := range strings.Lines(string(data)) {
		name, text, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			t.Fatalf("line %q", line)
		}
		files[name] = text
	}
	got, why := readTemperatures(syntheticChips(t, files))
	if why != "" || len(got) != 24 {
		t.Fatalf("why %q, %d sensors, want 24: %+v", why, len(got), got)
	}
	none, noLimit := unknownSensor("the chip does not give it"), unknownSensor("the value is not plausible")
	for _, want := range []TemperatureSensor{
		{"acpitz", "temp1", celsius(62), none, none},
		{"nvme", "Composite", celsius(43.85), celsius(82.85), celsius(84.85)},
		{"nvme", "Sensor 1", celsius(62.85), noLimit, none},
		{"iwlwifi_1", "temp1", celsius(49), none, none},
		{"coretemp", "Package id 0", celsius(64), celsius(105), celsius(105)},
		{"coretemp", "Core 33", celsius(57), celsius(105), celsius(105)},
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %+v in %+v", want, got)
		}
	}
	for _, sensor := range got {
		if !sensor.C.Known {
			t.Errorf("a recorded temperature is unknown: %+v", sensor)
		}
	}
}

func TestSensorListMissingIsNotEmpty(t *testing.T) {
	s := &Sampler{SysRoot: t.TempDir(), ProcRoot: t.TempDir()}
	if got := s.Sensors(); !got.At.IsZero() || got.TemperaturesKnown {
		t.Errorf("readings before the first look: %+v", got)
	}
	readSample(t, s)
	got := s.Sensors()
	if got.At.IsZero() || got.TemperaturesKnown || got.TemperaturesWhy == "" {
		t.Errorf("a missing list is not unknown: %+v", got)
	}
	for _, load := range got.Load {
		if load.Known || load.Why == "" {
			t.Errorf("load without a source = %+v", load)
		}
	}
	empty := t.TempDir()
	if err := os.MkdirAll(filepath.Join(empty, "class/hwmon"), 0o755); err != nil {
		t.Fatal(err)
	}
	s = &Sampler{SysRoot: empty, ProcRoot: t.TempDir()}
	readSample(t, s)
	if got := s.Sensors(); !got.TemperaturesKnown || len(got.Temperatures) != 0 {
		t.Errorf("an empty list = %+v, want known and empty", got)
	}
}

func readSample(t *testing.T, s *Sampler) Sample {
	t.Helper()
	sample, err := s.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return sample
}

// Hot chips that Marshal did not read before must not reach a rule.
func TestSensorsChangeNoSampleAndNoRule(t *testing.T) {
	read := func(extra bool) (Sample, SensorReadings) {
		root := t.TempDir()
		if err := os.CopyFS(root, os.DirFS("testdata/sys")); err != nil {
			t.Fatal(err)
		}
		if extra {
			for name, text := range map[string]string{"name": "acpitz", "temp1_input": "120000", "temp1_crit": "90000"} {
				path := filepath.Join(root, "class/hwmon/hwmon7", name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		s := &Sampler{SysRoot: root, ProcRoot: "testdata/proc", NvidiaSmiBin: "synthetic-missing-nvidia-smi"}
		sample := readSample(t, s)
		sample.At = time.Unix(1000, 0)
		return sample, s.Sensors()
	}
	plain, before := read(false)
	hot, after := read(true)
	if len(after.Temperatures) != len(before.Temperatures)+1 {
		t.Fatalf("the extra chip was not read: %+v", after)
	}
	if !reflect.DeepEqual(plain, hot) {
		t.Errorf("the sample changed:\n%+v\n%+v", plain, hot)
	}
	_, want := DefaultPolicy().Evaluate([]Sample{plain}, State{})
	if _, got := DefaultPolicy().Evaluate([]Sample{hot}, State{}); !reflect.DeepEqual(got, want) {
		t.Errorf("actions = %+v, want %+v", got, want)
	}
	if after.Load != [3]SensorValue{celsius(0.45), celsius(0.55), celsius(0.65)} {
		t.Errorf("load = %+v", after.Load)
	}
}

func TestSensorsReadOnceAMinuteAndForget(t *testing.T) {
	root := syntheticChips(t, map[string]string{"hwmon0/name": "coretemp", "hwmon0/temp1_input": "50000"})
	input := filepath.Join(root, "class/hwmon/hwmon0/temp1_input")
	s := &Sampler{}
	start := time.Unix(1000, 0)
	look := func(at time.Time) SensorValue {
		t.Helper()
		s.readSensors(t.Context(), t.TempDir(), root, &Sample{At: at})
		got := s.Sensors()
		if len(got.Temperatures) != 1 {
			t.Fatalf("sensors %+v", got)
		}
		got.Temperatures[0].Chip = "changed by the caller"
		if s.Sensors().Temperatures[0].Chip != "coretemp" {
			t.Fatal("a caller can change the kept readings")
		}
		return got.Temperatures[0].C
	}
	if got := look(start); got != celsius(50) {
		t.Fatalf("first = %+v", got)
	}
	if err := os.WriteFile(input, []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := look(start.Add(SensorsEvery - time.Second)); got != celsius(50) {
		t.Errorf("read again within a minute: %+v", got)
	}
	if got := look(start.Add(SensorsEvery)); got.Known || got.Value != 0 {
		t.Errorf("a failed reading kept %+v", got)
	}
	if err := os.WriteFile(input, []byte("51000"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A clock that was set back does not stop the readings.
	if got := look(start.Add(-time.Hour)); got != celsius(51) {
		t.Errorf("after the clock was set back = %+v", got)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	s.readSensors(ended, "", t.TempDir(), &Sample{At: start.Add(time.Hour)})
	if got := s.Sensors(); !got.At.Equal(start.Add(-time.Hour)) {
		t.Errorf("a stopped look replaced the readings: %+v", got)
	}
}

func TestParseSysctlLoad(t *testing.T) {
	// The first two answers are recordings of macOS, the second with German
	// number formats.
	for answer, want := range map[string][3]float64{
		"{ 5.41 6.32 6.18 }\n": {5.41, 6.32, 6.18},
		"{ 3,81 5,70 5,97 }\n": {3.81, 5.7, 5.97},
		"{ 0.00 0.00 0.00 }":   {},
	} {
		got := parseSysctlLoad(answer)
		if got != [3]SensorValue{celsius(want[0]), celsius(want[1]), celsius(want[2])} {
			t.Errorf("%q = %+v", answer, got)
		}
	}
	for _, answer := range []string{
		"", "{ }", "{ 1.0 2.0 }", "{ 1.0 2.0 3.0", "1.0 2.0 3.0", "{ 1.0 2.0 3.0 4.0 }", "{ 1.0 x 3.0 }",
		"{ -1.0 2.0 3.0 }", "{ NaN 2.0 3.0 }", "{ 1.0 2.0 Inf }", "{ 1.0 2.0 3.0 }\n{ 1.0 2.0 3.0 }",
		"sysctl: unknown oid 'vm.loadavg'",
	} {
		for _, got := range parseSysctlLoad(answer) {
			if got.Known || got.Value != 0 || got.Why == "" {
				t.Errorf("%q = %+v, want unknown with a reason", answer, got)
			}
		}
	}
}

func TestSysctlToolFailureIsUnknown(t *testing.T) {
	dir := t.TempDir()
	script := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, binary := range []string{
		filepath.Join(dir, "missing"),
		script("fails", "echo '{ 1.0 2.0 3.0 }'; exit 1"),
		script("hangs", "exec sleep 20"),
	} {
		start := time.Now()
		for _, got := range readSysctlLoad(t.Context(), binary) {
			if got.Known {
				t.Errorf("%s = %+v", filepath.Base(binary), got)
			}
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("%s took %s", filepath.Base(binary), took)
		}
	}
}

// On a Mac the sample has the load that the kernel counts now, and the sensors
// keep the one they asked their tool for.
func TestMacSampleHasTheLoad(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	s := NewSampler()
	s.sensors.sysctl = filepath.Join(t.TempDir(), "sysctl")
	if err := os.WriteFile(s.sensors.sysctl, []byte("#!/bin/sh\necho '{ 90.00 80.00 70.00 }'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sample := readSample(t, s)
	got := s.Sensors()
	if got.Load[0].Known && got.Load[0].Value != 90 {
		t.Errorf("load = %+v", got.Load)
	}
	if !got.Load[0].Known && strings.TrimSpace(got.Load[0].Why) == "" {
		t.Errorf("unknown load without a reason: %+v", got.Load)
	}
	if !sample.CPULoadAvgKnown || sample.CPULoadAvg1 < 0 || sample.CPULoadAvg1 > 10000 || !sample.CPUTicksKnown || sample.CPUThreads == 0 {
		t.Errorf("a Mac cannot be seen as busy: %+v", sample)
	}
	if got.TemperaturesKnown {
		t.Errorf("a Mac listed temperatures: %+v", got)
	}
}

// TestSensorsLive shows what this machine answers; every machine is different,
// so it only checks that a known value is plausible and an unknown one has a
// reason.
func TestSensorsLive(t *testing.T) {
	s := NewSampler()
	readSample(t, s)
	got := s.Sensors()
	t.Logf("temperatures known %v %s, load %+v", got.TemperaturesKnown, got.TemperaturesWhy, got.Load)
	values := slices.Clone(got.Load[:])
	for _, sensor := range got.Temperatures {
		t.Logf("%+v", sensor)
		values = append(values, sensor.C, sensor.HighC, sensor.CriticalC)
	}
	for _, v := range values {
		if v.Known == (v.Why != "") {
			t.Errorf("value %+v", v)
		}
	}
}
