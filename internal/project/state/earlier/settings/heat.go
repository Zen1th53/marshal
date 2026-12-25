package settings

import "strconv"

// Heat is what the user had chosen about a hot computer. 0 is nothing.
type Heat struct {
	Off         bool
	From, Until int // °C of the processor
	Seconds     int // the time over which the temperature was averaged
}

// ReadHeat reads it. Without a file nothing was chosen.
func ReadHeat() (Heat, error) {
	kept, err := readPreferences()
	if err != nil {
		return Heat{}, err
	}
	number := func(key string) int {
		n, _ := strconv.Atoi(kept.Values[key])
		return n
	}
	return Heat{Off: kept.Values["thermal-enabled"] == "off", From: number("thermal-trigger"), Until: number("thermal-release"),
		Seconds: number("thermal-window")}, nil
}
