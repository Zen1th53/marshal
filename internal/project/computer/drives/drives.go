package drives

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Drive is a drive that tells its temperature.
type Drive struct {
	Name    string // its model; may be empty
	Celsius float64
	Hot     float64 // from here on it is too hot for its kind
	Key     string  // tells one from another while the computer runs
}

// Where a drive begins to be too hot: one without moving parts slows down a
// little later, and one with them wears out.
const (
	hotFlash = 75
	hotOther = 60
)

// Read lists the drives of a Linux computer that tell it. Other systems tell none.
func Read() []Drive { return from("/sys") }

func from(sys string) (all []Drive) {
	chips, _ := filepath.Glob(filepath.Join(sys, "class/hwmon/*"))
	for _, chip := range chips {
		d := Drive{Key: filepath.Base(chip), Name: text(filepath.Join(chip, "device/model"))}
		switch text(filepath.Join(chip, "name")) {
		case "nvme":
			d.Hot = hotFlash
		case "drivetemp":
			d.Hot = hotOther
			if !turns(chip) {
				d.Hot = hotFlash
			}
		default:
			continue
		}
		// The first one is the drive as a whole.
		milli, err := strconv.ParseFloat(text(filepath.Join(chip, "temp1_input")), 64)
		// A sensor that is not connected gives numbers far outside.
		if d.Celsius = milli / 1000; err == nil && d.Celsius > 0 && d.Celsius < 150 {
			all = append(all, d)
		}
	}
	return all
}

// turns says that the drive has moving parts, also when that is not known.
func turns(chip string) bool {
	files, _ := filepath.Glob(filepath.Join(chip, "device/block/*/queue/rotational"))
	return len(files) == 0 || text(files[0]) != "0"
}

func text(file string) string {
	data, _ := os.ReadFile(file)
	return strings.TrimSpace(string(data))
}
