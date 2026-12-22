package hostwatch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Level 0 was recorded on a Mac. The other levels have the same form but are
// synthetic: a test must not heat the machine or change the system's value.
const (
	recordedThermalLevel0  = "com.apple.system.thermalpressurelevel 0\n"
	syntheticThermalLevel1 = "com.apple.system.thermalpressurelevel 1\n"
	syntheticThermalLevel2 = "com.apple.system.thermalpressurelevel 2\n"
	syntheticThermalLevel3 = "com.apple.system.thermalpressurelevel 3\n"
	syntheticThermalLevel4 = "com.apple.system.thermalpressurelevel 4\n"
)

// fakeNotifyutil answers only the exact read-only call.
func fakeNotifyutil(t *testing.T, path, output string) {
	t.Helper()
	script := "#!/bin/sh\n[ \"$*\" = '-g com.apple.system.thermalpressurelevel' ] || exit 9\nprintf '%s' '" + output + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinThermalPressureLevels(t *testing.T) {
	for output, want := range map[string]string{
		recordedThermalLevel0:  "nominal",
		syntheticThermalLevel1: "moderate",
		syntheticThermalLevel2: "heavy",
		syntheticThermalLevel3: "trapping",
		syntheticThermalLevel4: "sleeping",
	} {
		if got := parseDarwinThermalPressure(output); got != want {
			t.Errorf("%q = %q, want %q", output, got, want)
		}
	}
}

func TestDarwinThermalPressureMalformedIsUnknown(t *testing.T) {
	const key = darwinThermalPressureKey
	for _, output := range []string{
		"", "\n", "2", key, key + " ", key + " 5", key + " -1", key + " 1.0",
		key + " 02", key + " heavy", key + " 2 3", "com.example.other 2",
		key + " 2\n" + key + " 0", key + ": Failed",
	} {
		if got := parseDarwinThermalPressure(output); got != "" {
			t.Errorf("%q = %q, want unknown", output, got)
		}
	}
}

func TestDarwinThermalPressureToolFailureIsUnknown(t *testing.T) {
	dir := t.TempDir()
	if got := darwinThermalPressure(context.Background(), filepath.Join(dir, "missing")); got != "" {
		t.Errorf("missing tool = %q, want unknown", got)
	}
	for name, script := range map[string]string{
		"fails": "#!/bin/sh\necho 'com.apple.system.thermalpressurelevel 2'\nexit 1\n",
		"hangs": "#!/bin/sh\necho 'com.apple.system.thermalpressurelevel 2'\nexec sleep 20\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if got := darwinThermalPressure(context.Background(), path); got != "" {
			t.Errorf("tool that %s = %q, want unknown", name, got)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("tool that %s held the reading for %s", name, took)
		}
	}
}

// The sampler reads the level with its other slow readings, once a minute. A
// failed reading replaces the old word, and no level is turned into degrees.
func TestDarwinSamplerThermalPressure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notifyutil")
	fakeNotifyutil(t, path, syntheticThermalLevel3)
	// The runner may be slow to start a new script; only the first answer
	// needs the tool to finish in time.
	p := &platformSampler{notifyutil: path}
	now := time.Now()
	read := func(at time.Time) Sample {
		sample := Sample{At: at, NetInterface: "lo0"}
		p.read(context.Background(), &sample)
		return sample
	}

	hot := read(now)
	for try := 1; p.thermal == "" && try < 5; try++ {
		now = now.Add(darwinProbeEvery)
		hot = read(now)
	}
	if p.thermal != "trapping" {
		t.Fatalf("heat = %q, want trapping", p.thermal)
	}
	if hot.ThermalPressure != "trapping" {
		t.Errorf("published heat = %q, want trapping", hot.ThermalPressure)
	}
	if hot.CPUPackageTempCKnown || hot.CPUPackageTempC != 0 || len(hot.CPUCoreTempC) != 0 {
		t.Errorf("a level became degrees: %+v", hot)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	read(now.Add(darwinProbeEvery - time.Second))
	if p.thermal != "trapping" {
		t.Errorf("heat within the same minute = %q, want trapping", p.thermal)
	}
	unknown := read(now.Add(darwinProbeEvery))
	if p.thermal != "" {
		t.Errorf("heat after a failed reading = %q, want unknown", p.thermal)
	}

	state, actions := DefaultPolicy().Evaluate([]Sample{unknown}, State{})
	if state.ActiveRules["thermal_package_temp"] {
		t.Error("an unknown heat reading made the machine count as hot")
	}
	for _, action := range actions {
		if action.Rule == "thermal_package_temp" {
			t.Errorf("an unknown heat reading caused %+v", action)
		}
	}
}

func TestDarwinThermalPressureLive(t *testing.T) {
	if _, err := os.Stat(darwinNotifyutil); err != nil {
		t.Skip("this Mac has no notifyutil")
	}
	t.Logf("heat on this Mac: %q", darwinThermalPressure(context.Background(), darwinNotifyutil))
}

// The level comes from the system's tool, never from a library call of our own.
func TestDarwinSourcesImportNoNotifySymbol(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.go", "*.s"} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, found...)
	}
	if len(files) == 0 {
		t.Fatal("no sources found")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			imports := strings.HasPrefix(line, "//go:cgo_import_dynamic") || strings.Contains(line, "JMP")
			if imports && strings.Contains(line, "notify_") {
				t.Errorf("%s imports a notify function: %s", file, line)
			}
		}
	}
}
