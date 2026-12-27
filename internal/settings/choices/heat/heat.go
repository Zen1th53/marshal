package heat

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Choice is what was chosen about the warnings of heat. Every zero is the usual value.
type Choice struct {
	Off     bool    `json:"off,omitempty"`
	From    float64 `json:"from,omitempty"`    // °C at which the warning comes
	Until   float64 `json:"until,omitempty"`   // °C below which it goes; only an earlier Marshal let one choose it
	Seconds int     `json:"seconds,omitempty"` // the time over which the temperature is averaged
}

// What counts when nobody chose, and what makes sense.
const (
	usualFrom, usualUntil, usualSeconds = 90, 85, 30
	coldest, hottest, longest           = 40, 110, 60
	lessThanFrom                        = 5 // °C between From and the usual Until
)

// Usual is the choice with a zero in place of every value that is the usual one.
func (c Choice) Usual() Choice {
	if c.From == usualFrom {
		c.From = 0
	}
	if c.Until == min(usualUntil, c.from()-lessThanFrom) {
		c.Until = 0
	}
	if c.Seconds == usualSeconds {
		c.Seconds = 0
	}
	return c
}

func (c Choice) from() float64 {
	if c.From == 0 {
		return usualFrom
	}
	return c.From
}

func (c Choice) seconds() int {
	if c.Seconds == 0 {
		return usualSeconds
	}
	return c.Seconds
}

func (c Choice) makesSense() bool {
	return c.from() >= coldest && c.from() <= hottest && c.Until >= 0 && c.Until < c.from() && c.seconds() >= 1 && c.seconds() <= longest
}

// Read returns a saved value.
func Read(data []byte) Choice {
	var c Choice
	_ = json.Unmarshal(data, &c) // only what Fits is given
	return c
}

// Write returns the choice as it is saved.
func (c Choice) Write() []byte {
	data, _ := json.Marshal(c) // plain values: cannot fail
	return data
}

// Fits reports whether data is such a value.
func Fits(data []byte) bool {
	var c *Choice
	return json.Unmarshal(data, &c) == nil && c != nil && c.makesSense()
}

// Row is a row of options of which one is chosen.
type Row struct {
	Title   string
	Options []Option
}

// Option is one thing to click.
type Option struct {
	ID, Name string
	Chosen   bool
}

// Draw returns the rows of the setting id. The temperature and the time are there only
// where they count: the computer tells degrees, and the warnings are on.
func (c Choice) Draw(id string, degrees bool) []Row {
	rows := []Row{{Options: []Option{{id + "/on", "Yes", !c.Off}, {id + "/off", "No", c.Off}}}}
	if c.Off || !degrees {
		return rows
	}
	row := func(title, part, unit string, chosen float64, offered ...float64) {
		if !slices.Contains(offered, chosen) { // it came from an earlier Marshal
			offered = append(offered, chosen)
			slices.Sort(offered)
		}
		r := Row{Title: title}
		for _, n := range offered {
			r.Options = append(r.Options, Option{id + "/" + part + "/" + number(n), number(n) + unit, n == chosen})
		}
		rows = append(rows, r)
	}
	row("From", "from", " °C", c.from(), 80, 85, 90, 95)
	row("Measured over", "over", " seconds", float64(c.seconds()), 10, 30, 60)
	return rows
}

// Click changes the choice as the id of an option says. ok is false when there is no
// such option. A click means the same whatever was changed in another window meanwhile.
func (c Choice) Click(id, option string) (now Choice, ok bool) {
	// Only accept a visible choice, including a temperature imported with
	// a fractional part. Selecting the current value must preserve Until.
	for _, row := range c.Draw(id, true) {
		for _, o := range row.Options {
			if o.ID != option {
				continue
			}
			if o.Chosen {
				return c, true
			}
			return c.apply(strings.Split(option, "/")[1:])
		}
	}
	return c, false
}

func (c Choice) apply(path []string) (Choice, bool) {
	if len(path) == 1 {
		c.Off = path[0] == "off"
		return c, true
	}
	n, err := strconv.Atoi(path[1])
	if err != nil {
		return c, false
	}
	switch path[0] {
	case "from":
		if float64(n) != c.from() { // the old lower temperature belongs to the old upper one
			c.From, c.Until = float64(n), 0
		}
	case "over":
		c.Seconds = n
	default:
		return c, false
	}
	return c.Usual(), n > 0 && c.makesSense()
}

// Words says the choice.
func (c Choice) Words() string {
	if c.Off {
		return "No"
	}
	words := "Yes"
	if c.From != 0 || c.Until != 0 {
		words += ", from " + number(c.from()) + " °C"
	}
	if c.Until != 0 {
		words += " until it is below " + number(c.Until) + " °C"
	}
	if c.Seconds != 0 {
		words += fmt.Sprintf(", measured over %d seconds", c.Seconds)
	}
	return words
}

func number(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }
